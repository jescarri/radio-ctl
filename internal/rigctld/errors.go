package rigctld

import (
	"bytes"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// execute applies the gates upstream checks between argument parsing and the
// command routine, then runs the routine with the rig operation lock held
// (rigctld's sync_cb mutex).
//
// Password gate (rigctld -A): until \password succeeds, every command with a
// first argument name is refused with ESECURITY, except the handshake set
// whose arg1 is "ChkVFO", "VFO" or "Password" (so `rigctl -m 2` can open);
// argument-less commands and streaming commands follow upstream's rule too.
func (s *Server) execute(c *conn, e *cmdEntry, vfo rig.VFO, p1, p2, p3 *string, out *bytes.Buffer) int {
	stream := e.cmd >= 0xb0 && e.cmd <= 0xba
	pre := e.arg[0] == "ChkVFO" || e.arg[0] == "VFO" || e.arg[0] == "Password"
	if s.cfg.Password != "" && !c.authed && (e.arg[0] != "" || stream) && !pre {
		return rESECURITY
	}
	cl := &call{srv: s, conn: c, e: e, vfo: vfo, out: out}
	if p1 != nil {
		cl.a1 = *p1
	}
	if p2 != nil {
		cl.a2 = *p2
	}
	if p3 != nil {
		cl.a3 = *p3
	}
	ret := rOK
	_ = s.rig.DoHamlib(func(sess *rig.Session) error {
		cl.s = sess
		ret = e.fn(cl)
		return nil
	})
	return ret
}
