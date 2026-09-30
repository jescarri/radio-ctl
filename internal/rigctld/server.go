package rigctld

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"sync"
	"sync/atomic"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Server is the rigctld TCP listener over one *rig.Rig.
type Server struct {
	rig *rig.Rig
	cfg Config

	mu      sync.Mutex
	ln      net.Listener
	conns   map[net.Conn]struct{}
	closing bool

	// Process-wide state that upstream keeps in statics.
	chkVFOExecuted atomic.Bool   // chk_vfo_executed: \dump_state key=value block
	lock           atomic.Bool   // lock_mode: \set_lock_mode
	separator      atomic.Uint32 // rig_resp_sep: \set_separator
	twiddle        atomic.Int64
	cacheMS        atomic.Int64
}

// New builds a Server. It does not listen until Listen or Serve.
func New(r *rig.Rig, cfg Config) *Server {
	s := &Server{rig: r, cfg: cfg.withDefaults(), conns: map[net.Conn]struct{}{}}
	s.separator.Store('\n')
	s.cacheMS.Store(500)
	return s
}

func (s *Server) lockMode() bool { return s.lock.Load() }

// Listen binds cfg.ListenAddr and serves until Close.
func (s *Server) Listen() error {
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Addr returns the bound address once listening (nil before).
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Serve accepts connections on ln until Close.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	for {
		c, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closing := s.closing
			s.mu.Unlock()
			if closing || errors.Is(err, net.ErrClosed) {
				return nil
			}
			s.cfg.Logger.Warn("rigctld accept", "err", err)
			continue
		}
		s.mu.Lock()
		if s.closing || len(s.conns) >= s.cfg.MaxClients {
			s.mu.Unlock()
			s.cfg.Logger.Warn("rigctld: client rejected (max clients)", "remote", c.RemoteAddr())
			c.Close()
			continue
		}
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		go s.serveConn(c)
	}
}

// Close stops the listener and disconnects all clients.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closing = true
	ln := s.ln
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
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

// conn is the per-connection protocol state (handle_socket locals).
type conn struct {
	in            *stream
	nc            net.Conn
	ext           bool // ext_resp
	sep           byte // my_resp_sep
	vfoOpt        bool // handle_data->vfo_mode
	authed        bool // is_passwordOK
	lastWasRet    bool
	clientVersion string
	halt          bool
}

func (s *Server) serveConn(nc net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, nc)
		s.mu.Unlock()
		nc.Close()
	}()
	s.cfg.Logger.Info("rigctld client connected", "remote", nc.RemoteAddr())
	c := &conn{in: &stream{br: bufio.NewReaderSize(nc, 4096)}, nc: nc, sep: '\n', vfoOpt: s.cfg.VFOMode}
	for {
		var out bytes.Buffer
		keep := s.parseOne(c, &out)
		if out.Len() > 0 {
			if _, err := nc.Write(out.Bytes()); err != nil {
				return
			}
		}
		if !keep {
			s.cfg.Logger.Info("rigctld client disconnected", "remote", nc.RemoteAddr())
			return
		}
	}
}

// parseOne reads and executes one command (one call of rigctl_parse). It
// returns false when the connection must end.
func (s *Server) parseOne(c *conn, out *bytes.Buffer) bool {
	in := c.in
	var cmd byte
	longForm := false
	for {
		b, err := in.getc()
		if err != nil {
			return false
		}
		if b == '+' {
			c.ext = true
			if b, err = in.getc(); err != nil {
				return false
			}
		}
		if b != '\\' && b != '_' && b != '#' && b != '(' && b != ')' && ispunct(b) {
			c.ext = true
			c.sep = b
			if b, err = in.getc(); err != nil {
				return false
			}
		}
		if b == '\\' {
			first, err := in.getc()
			if err != nil {
				return false
			}
			rest, _ := in.token(maxName - 1)
			cmd = parseArg(string(first) + rest)
			longForm = true
			break
		}
		if b == '\n' || b == '\r' {
			if c.lastWasRet {
				return true
			}
			c.lastWasRet = true
			continue
		}
		cmd = b
		break
	}
	c.lastWasRet = false

	if cmd == '#' && !longForm {
		in.discardLine()
		return true
	}
	if (cmd == 'q' || cmd == 'Q') && !longForm {
		out.WriteString("RPRT 0\n")
		return false
	}
	if cmd == '?' && !longForm {
		out.WriteString(usage())
		return true
	}
	e := findCmd(cmd)
	if e == nil {
		if longForm {
			// Deviation: upstream would go on to interpret the unknown
			// command's arguments as commands; discard them instead.
			in.discardLine()
		}
		if cmd != ' ' {
			s.cfg.Logger.Debug("rigctld: unknown command", "cmd", cmd)
		}
		return true
	}

	// Arguments, read exactly as rigctl_parse reads them.
	vfo := rig.VFOCurr
	if e.flags&argNoVFO == 0 && c.vfoOpt {
		if _, err := in.getc(); err != nil {
			return false
		}
		tok, err := in.token(maxArg)
		if err != nil {
			return false
		}
		vfo = rig.ParseVFO(tok)
	}
	var p1, p2, p3 *string
	if e.flags&argInLine != 0 && e.flags&argIn1 != 0 && e.arg[0] != "" {
		l, err := in.line()
		if err != nil {
			return false
		}
		if l == "\n" {
			if l, err = in.line(); err != nil {
				return false
			}
		}
		if i := bytes.IndexByte([]byte(l), '\n'); i >= 0 {
			l = l[:i]
		}
		if len(l) > 0 && l[0] == ' ' {
			l = l[1:]
		}
		p1 = &l
	} else if e.flags&argIn1 != 0 && e.arg[0] != "" {
		if _, err := in.getc(); err != nil {
			return false
		}
		t, err := in.token(maxArg)
		if err != nil {
			return false
		}
		p1 = &t
	}
	if p1 != nil && (len(*p1) == 0 || (*p1)[0] != '?') && e.flags&argIn2 != 0 && e.arg[1] != "" {
		if _, err := in.getc(); err != nil {
			return false
		}
		t, err := in.token(maxArg)
		if err != nil {
			return false
		}
		p2 = &t
	}
	if p1 != nil && (len(*p1) == 0 || (*p1)[0] != '?') && e.flags&argIn3 != 0 && e.arg[2] != "" {
		t, err := in.token(maxArg)
		if err != nil {
			return false
		}
		p3 = &t
	}
	if p1 != nil {
		v := stripQuotes(*p1)
		p1 = &v
	}

	// ERP header: "<long name>:[ <vfo>][ <args>]<sep>" (not for \chk_vfo).
	if c.ext && cmd != 0xf0 {
		out.WriteString(e.name + ":")
		if c.vfoOpt {
			out.WriteString(" " + vfo.String())
		}
		if p1 != nil {
			a1 := *p1
			if cmd == 'b' {
				a1 = firstLine(a1)
			}
			if c.vfoOpt && cmd != 0xf3 {
				out.WriteString(":" + a1)
			} else {
				out.WriteString(" " + a1)
			}
		}
		if p2 != nil {
			out.WriteString(" " + *p2)
		}
		if p3 != nil {
			out.WriteString(" " + *p3)
		}
		out.WriteByte(c.sep)
	}

	retcode := s.execute(c, e, vfo, p1, p2, p3, out)

	// Response framing (the tail of rigctl_parse).
	if retcode != rOK {
		out.WriteString("RPRT " + itoa(retcode) + "\n")
		c.ext = false
		c.sep = '\n'
	} else {
		switch {
		case e.flags&argOut == 0 && !c.ext && cmd != 0xf0:
			out.WriteString("RPRT 0\n")
		case c.ext && cmd != 0xf0:
			out.WriteString("RPRT 0\n")
			c.ext = false
			c.sep = '\n'
		}
	}
	if c.sep != '\n' {
		out.WriteByte('\n')
	}
	if c.halt {
		out.Reset() // \halt exits without replying
		return false
	}
	return true
}

func firstLine(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' || s[i] == '\n' {
			return s[:i]
		}
	}
	return s
}

func itoa(v int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
		if v == 0 {
			break
		}
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
