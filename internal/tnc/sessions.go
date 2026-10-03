package tnc

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/ax25"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tnc/agw"
)

// Connected-mode AX.25 sessions (BBS, nodes, keyboard-to-keyboard) through
// Direwolf's v2.2 state machine over AGW. One session per remote station.

// Session states.
const (
	SessConnecting   = "connecting"
	SessConnected    = "connected"
	SessDisconnected = "disconnected"
)

// Line is one line of a session's screen.
type Line struct {
	T    time.Time `json:"t"`
	Dir  string    `json:"dir"` // in | out | sys
	Text string    `json:"text"`
}

// Session is one connection.
type Session struct {
	Remote   string    `json:"remote"`
	Via      []string  `json:"via,omitempty"`
	State    string    `json:"state"`
	Incoming bool      `json:"incoming"`
	Since    time.Time `json:"since"`
	Lines    []Line    `json:"lines,omitempty"`
	partial  string    // inbound text not yet terminated by CR
}

// SessionEvent is the bus payload: the session state plus new lines.
type SessionEvent struct {
	Remote string `json:"remote"`
	State  string `json:"state"`
	Lines  []Line `json:"lines,omitempty"`
}

const maxSessionLines = 2000

// paclen bounds one 'D' frame (Direwolf's default PACLEN is 256).
const paclen = 200

type sessions struct {
	svc *Service
	mu  sync.Mutex
	m   map[string]*Session
}

func (ss *sessions) publish(s *Session, lines []Line) {
	ss.svc.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventTNCSession, Name: s.Remote,
		Data: SessionEvent{Remote: s.Remote, State: s.State, Lines: lines}})
}

func (ss *sessions) add(s *Session, l Line) {
	s.Lines = append(s.Lines, l)
	if len(s.Lines) > maxSessionLines {
		s.Lines = s.Lines[len(s.Lines)-maxSessionLines:]
	}
}

// event handles AGW 'C' (connected), 'D' (data) and 'd' (disconnected).
// CallFrom is the remote station, CallTo our callsign.
func (ss *sessions) event(f *agw.Frame) {
	remote := strings.ToUpper(f.CallFrom)
	now := time.Now()
	ss.mu.Lock()
	s := ss.m[remote]
	if s == nil {
		s = &Session{Remote: remote, Since: now, State: SessDisconnected, Incoming: f.Kind == 'C'}
		ss.m[remote] = s
	}
	var lines []Line
	switch f.Kind {
	case 'C':
		s.State = SessConnected
		l := Line{T: now, Dir: "sys", Text: strings.TrimSpace(string(f.Data))}
		ss.add(s, l)
		lines = append(lines, l)
	case 'd':
		s.State = SessDisconnected
		l := Line{T: now, Dir: "sys", Text: strings.TrimSpace(string(f.Data))}
		ss.add(s, l)
		lines = append(lines, l)
	case 'D':
		text := s.partial + strings.ReplaceAll(string(f.Data), "\n", "")
		parts := strings.Split(text, "\r")
		s.partial = parts[len(parts)-1]
		for _, p := range parts[:len(parts)-1] {
			l := Line{T: now, Dir: "in", Text: p}
			ss.add(s, l)
			lines = append(lines, l)
		}
		// A prompt without CR (e.g. "Enter command >") is shown at once.
		if s.partial != "" && len(lines) == 0 {
			l := Line{T: now, Dir: "in", Text: s.partial}
			s.partial = ""
			ss.add(s, l)
			lines = append(lines, l)
		}
	}
	cp := *s
	ss.mu.Unlock()
	ss.publish(&cp, lines)
}

func (ss *sessions) dropAll(why string) {
	ss.mu.Lock()
	var changed []*Session
	for _, s := range ss.m {
		if s.State != SessDisconnected {
			s.State = SessDisconnected
			ss.add(s, Line{T: time.Now(), Dir: "sys", Text: why})
			cp := *s
			changed = append(changed, &cp)
		}
	}
	ss.mu.Unlock()
	for _, s := range changed {
		ss.publish(s, nil)
	}
}

// Connect opens a session to remote through via.
func (s *Service) Connect(remote string, via []string) (Session, error) {
	if why := s.TXBlocked(); why != "" {
		return Session{}, fmt.Errorf("tnc: cannot transmit: %s", why)
	}
	a, err := ax25.ParseAddress(remote)
	if err != nil {
		return Session{}, err
	}
	for i, v := range via {
		d, err := ax25.ParseAddress(v)
		if err != nil {
			return Session{}, err
		}
		via[i] = d.String()
	}
	c, err := s.agwClient()
	if err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	call := s.call
	s.mu.Unlock()
	remote = a.String()
	ss := s.sessions
	ss.mu.Lock()
	sess := ss.m[remote]
	if sess != nil && sess.State != SessDisconnected {
		cp := *sess
		ss.mu.Unlock()
		return cp, errors.New("tnc: already connected or connecting to " + remote)
	}
	if sess == nil {
		sess = &Session{Remote: remote}
		ss.m[remote] = sess
	}
	sess.Via, sess.State, sess.Incoming, sess.Since = via, SessConnecting, false, time.Now()
	l := Line{T: time.Now(), Dir: "sys", Text: "connecting to " + remote + viaText(via)}
	ss.add(sess, l)
	cp := *sess
	ss.mu.Unlock()
	if err := c.Connect(0, call, remote, via); err != nil {
		return cp, err
	}
	ss.publish(&cp, []Line{l})
	return cp, nil
}

func viaText(via []string) string {
	if len(via) == 0 {
		return ""
	}
	return " via " + strings.Join(via, ",")
}

// SendSession sends a line on a connected session.
func (s *Service) SendSession(remote, text string) error {
	remote = strings.ToUpper(remote)
	ss := s.sessions
	ss.mu.Lock()
	sess := ss.m[remote]
	if sess == nil || sess.State != SessConnected {
		ss.mu.Unlock()
		return errors.New("tnc: not connected to " + remote)
	}
	ss.mu.Unlock()
	c, err := s.agwClient()
	if err != nil {
		return err
	}
	s.mu.Lock()
	call := s.call
	s.mu.Unlock()
	data := strings.ReplaceAll(text, "\n", "\r") + "\r"
	for len(data) > 0 {
		n := min(len(data), paclen)
		if err := c.SendData(0, call, remote, []byte(data[:n])); err != nil {
			return err
		}
		data = data[n:]
	}
	ss.mu.Lock()
	l := Line{T: time.Now(), Dir: "out", Text: text}
	ss.add(sess, l)
	cp := *sess
	ss.mu.Unlock()
	ss.publish(&cp, []Line{l})
	return nil
}

// Disconnect ends a session.
func (s *Service) Disconnect(remote string) error {
	remote = strings.ToUpper(remote)
	c, err := s.agwClient()
	if err != nil {
		return err
	}
	s.mu.Lock()
	call := s.call
	s.mu.Unlock()
	return c.Disconnect(0, call, remote)
}

// Sessions lists sessions (with their screens).
func (s *Service) Sessions() []Session {
	ss := s.sessions
	ss.mu.Lock()
	defer ss.mu.Unlock()
	out := make([]Session, 0, len(ss.m))
	for _, x := range ss.m {
		cp := *x
		cp.Lines = append([]Line(nil), x.Lines...)
		out = append(out, cp)
	}
	return out
}

// CloseSession forgets a disconnected session's screen.
func (s *Service) CloseSession(remote string) error {
	remote = strings.ToUpper(remote)
	ss := s.sessions
	ss.mu.Lock()
	defer ss.mu.Unlock()
	x := ss.m[remote]
	if x == nil {
		return errors.New("tnc: no session with " + remote)
	}
	if x.State != SessDisconnected {
		return errors.New("tnc: disconnect first")
	}
	delete(ss.m, remote)
	return nil
}
