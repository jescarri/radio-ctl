package rigctld

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"sync"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Server is the rigctld wire-protocol listener. It owns the accept loop and
// hands each connection to a per-connection goroutine that runs the line
// reader + dispatcher (PLAN.md §1.5: one detached thread per connection).
type Server struct {
	cmd rig.Command
	st  rig.Stateful
	cfg Config

	log *log.Logger

	ln net.Listener

	mu      sync.Mutex
	active  int
	conns   map[net.Conn]struct{}
	closing bool
}

// New builds a Server over the shared dispatch surface. cmd and st are the
// same state engine (st embeds cmd); both are required so the server can use
// Command for per-command ops and Stateful for caps/state queries.
func New(cmd rig.Command, st rig.Stateful, cfg Config) *Server {
	cfg = cfg.applyDefaults()
	return &Server{
		cmd:   cmd,
		st:    st,
		cfg:   cfg,
		log:   stderrLogger(),
		conns: make(map[net.Conn]struct{}),
	}
}

// Listen starts the TCP listener (dual-stack when no host is pinned) and
// runs the accept loop until Close. The accept loop blocks; call from a
// goroutine or use it as the server's main loop. It returns nil after Close
// has stopped the loop, or an error if the listener itself fails.
func (s *Server) Listen() error {
	ln, err := net.Listen("tcp", s.cfg.listenerAddr())
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	defer ln.Close()
	return s.serve(ln)
}

// Serve runs the accept loop on an existing listener and blocks until Close.
// It is exported so external callers (cmd/rigctrld, cross-package tests) can
// bind a pre-resolved listener; production may also use Listen().
func (s *Server) Serve(ln net.Listener) error { return s.serve(ln) }

// serve runs the accept loop on an existing listener. Tests use it with a
// pre-bound 127.0.0.1:0 listener; production paths go through Listen. It
// registers the listener so Close always stops the loop, regardless of how
// it was started.
func (s *Server) serve(ln net.Listener) error {
	s.mu.Lock()
	if s.ln == nil {
		s.ln = ln
	}
	s.mu.Unlock()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.closed() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			// Transient accept errors on a live listener: log and keep
			// serving (matches daemon behavior; never crash the loop).
			s.log.Printf("accept: %v", err)
			continue
		}
		if !s.track(conn) {
			// Beyond MaxClients: reject with a clean close, no reply.
			s.log.Printf("client rejected: max clients (%d) reached", s.cfg.MaxClients)
			conn.Close()
			continue
		}
		go s.serveConn(conn)
	}
}

// Close stops the listener and closes all active client connections. It is
// idempotent.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return nil
	}
	s.closing = true
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.conns = make(map[net.Conn]struct{})
	var ln net.Listener
	if s.ln != nil {
		ln = s.ln
		s.ln = nil
	}
	s.mu.Unlock()

	if ln != nil {
		ln.Close()
	}
	for _, c := range conns {
		c.Close()
	}
	return nil
}

func (s *Server) closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

// track registers a connection and reports whether it was admitted under the
// MaxClients cap.
func (s *Server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.active >= s.cfg.MaxClients {
		return false
	}
	s.active++
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) untrack(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.conns[conn]; ok {
		delete(s.conns, conn)
		s.active--
	}
}

// connection carries the per-connection protocol state. One goroutine owns
// it (serveConn), so no locking is needed.
type connection struct {
	// chkVFO is set once \chk_vfo has been executed on this connection;
	// \dump_state emits its key=value block only when it is true (upstream
	// 3.3-compatibility gate, rigctl_parse.c dump_state).
	chkVFO bool
	// authed is set once the per-connection password check passes (only used
	// when Config.PasswordMode is enabled; off by default — PLAN §1.5/§6).
	authed bool
	// lockMode, when true, suppresses mode changes on this connection
	// (upstream \set_lock_mode semantics: locking affects set_mode only).
	lockMode bool
}

// serveConn runs the line reader/dispatcher for one client until EOF or an
// unrecoverable read error. One goroutine per connection (upstream parity).
func (s *Server) serveConn(conn net.Conn) {
	defer s.untrack(conn)
	defer conn.Close()

	r := bufio.NewReaderSize(conn, 4096)
	w := newResponder(conn, s.cfg.LegacyResponses)
	cs := &connection{}

	for {
		line, err := r.ReadString('\n')
		if len(line) > 0 {
			s.handleLine(w, cs, trimEOL(line))
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.log.Printf("client read: %v", err)
			}
			return
		}
	}
}

// handleLine dispatches one LF-terminated (EOL-stripped) client line.
// cs is the per-connection state (chk_vfo gate).
func (s *Server) handleLine(w *responder, cs *connection, line string) {
	switch {
	case line == "":
		return // blank line: no command, no reply (upstream ignores it).
	case line[0] == '#':
		return // comment: consumed silently, no reply (PLAN.md §1.5).
	case line == "?":
		w.writeHelp()
		return
	}

	p, ok := parseLine(line)
	if !ok {
		// Malformed framing (overlong token): reject with EINVAL. Unknown
		// but well-formed commands are silent — see dispatch below.
		s.log.Printf("malformed line rejected: %q", short(line))
		w.emitFailure(1) // EINVAL
		return
	}

	e, known := table[p.token]
	if !known {
		// Unknown command: silent on the wire, logged to stderr
		// (PLAN.md §6 decision — deliberate upstream parity).
		s.log.Printf("unknown command: %q", short(line))
		return
	}

	// Password gate (only when enabled): all commands except the upstream
	// exemption list require a prior successful \password on this connection.
	if s.cfg.PasswordMode && !cs.authed && !passwordExempt(p.token) {
		s.log.Printf("command %q rejected: not authenticated", short(line))
		w.emitFailure(RIG_ESECURITY)
		return
	}

	d := &dispatcher{srv: s, conn: cs, p: p}
	w.setCommand(p.erp, e.key)
	defer w.resetCommand() // ERP state auto-resets after each command.

	r := e.h(d)
	if r.raw != "" {
		// Exempt handshake op (e.g. \chk_vfo, \dump_state): verbatim,
		// exempt from ERP and password (PLAN.md §1.5). terminator=true
		// appends the success line afterwards (\dump_caps → RPRT 0/OK).
		w.w.Write([]byte(r.raw))
		if r.terminator {
			if s.cfg.LegacyResponses {
				w.w.Write([]byte("OK\n"))
			} else {
				w.w.Write([]byte("RPRT 0\n"))
			}
		}
		return
	}
	if code := errCode(r.err); code == 0 {
		w.emitSuccess(r.records)
	} else {
		w.emitFailure(code)
	}
}

// trimEOL strips a trailing LF and an optional preceding CR (CRLF input is
// tolerated; output is always LF-terminated).
func trimEOL(s string) string {
	if len(s) > 0 && s[len(s)-1] == '\n' {
		s = s[:len(s)-1]
	}
	if len(s) > 0 && s[len(s)-1] == '\r' {
		s = s[:len(s)-1]
	}
	return s
}

// short truncates a line for log lines so a hostile client cannot flood the
// stderr log with megabyte tokens.
func short(s string) string {
	const max = 96
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}
