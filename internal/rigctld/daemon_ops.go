package rigctld

import (
	"crypto/subtle"
	"strconv"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// passwordExempt lists commands that bypass the per-connection password gate,
// matching upstream rigctld (PLAN §1.5): chk_vfo, get_vfo, password itself, and
// the streaming commands. Both short-form and long-name tokens are matched.
func passwordExempt(token string) bool {
	switch token {
	case "chk_vfo", "\xf0",
		"get_vfo", "v",
		"password", "\x98":
		return true
	}
	// Streaming commands 0xb0-0xba are exempt (and answered ENIMPL anyway).
	if len(token) == 1 && token[0] >= 0xb0 && token[0] <= 0xba {
		return true
	}
	return false
}

// hPassword: `\password <md5hex>` — constant-time compare against the configured
// digest; on success arms cs.authed for this connection (PLAN §1.5, off by default).
func hPassword(d *dispatcher) result {
	if !d.srv.cfg.PasswordMode {
		// Password mode disabled: accept any password so clients that always
		// send one still work (upstream behavior when built without -A is to
		// not require it; we answer success rather than error).
		d.conn.authed = true
		return result{}
	}
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("password")}
	}
	sent, err := parseMD5(d.p.args[0])
	if err != nil {
		return result{err: err}
	}
	want := d.srv.cfg.PasswordMD5
	if len(want) == 0 || subtle.ConstantTimeCompare(sent, want) != 1 {
		d.conn.authed = false
		return result{err: errSecurity("password")}
	}
	d.conn.authed = true
	return result{}
}

func parseMD5(s string) ([]byte, error) {
	b := make([]byte, len(s)/2)
	for i := 0; i < len(b); i++ {
		v, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, errInvalidArg("password")
		}
		b[i] = byte(v)
	}
	return b, nil
}

// errSecurity is the password-gate rejection (Hamlib ESECURITY, code 19).
type errSecurity string

func (e errSecurity) Error() string { return "rigctld: " + string(e) }

// errAccess is a lock-mode / access rejection (Hamlib EACCESS, code 22).
type errAccess string

func (e errAccess) Error() string { return "rigctld: " + string(e) }

// hPause: `\pause <secs>` — sleep, then ack (upstream daemon op).
func hPause(d *dispatcher) result {
	secs := 0
	if len(d.p.args) > 0 {
		if v, err := strconv.Atoi(d.p.args[0]); err == nil && v >= 0 {
			secs = v
		}
	}
	if secs > 3600 { // cap a hostile/huge value.
		secs = 3600
	}
	time.Sleep(time.Duration(secs) * time.Second)
	return result{}
}

// hHalt: `\halt` — ack then shut the daemon down (upstream rigctld-only op).
func hHalt(d *dispatcher) result {
	go func() { _ = d.srv.Close() }()
	return result{}
}

// --- no-op-with-correct-response daemon ops (meaningless for a CAT rig, but a
// client may send them; answer success so the exchange completes — PLAN §1.5). ---

func hSetCache(d *dispatcher) result  { return result{} } // \set_cache <ms>
func hGetCache(d *dispatcher) result  { return result{records: []string{"0"}} }
func hSetTwiddle(d *dispatcher) result { return result{} }  // \set_twiddle <secs>
func hGetTwiddle(d *dispatcher) result { return result{records: []string{"0"}} }

// --- lock mode (upstream: suppresses mode changes only) ---

func hSetLockMode(d *dispatcher) result {
	if len(d.p.args) > 0 {
		d.conn.lockMode = d.p.args[0] == "1" || strings.EqualFold(d.p.args[0], "ON")
	}
	return result{}
}

func hGetLockMode(d *dispatcher) result {
	s := "0"
	if d.conn.lockMode {
		s = "1"
	}
	return result{records: []string{s}}
}

// --- separator (ERP record separator; tracked, cosmetic for our surface) ---

func hSetSeparator(d *dispatcher) result  { return result{} }
func hGetSeparator(d *dispatcher) result  { return result{records: []string{" "}} }

// --- VFO option + info queries (answered from caps/state) ---

func hSetVfoOpt(d *dispatcher) result { return result{} } // \set_vfo_opt <status>

func hGetVfoInfo(d *dispatcher) result {
	hz, _ := d.srv.cmd.GetFreq(rig.VFOMain)
	m, pb, _ := d.srv.cmd.GetMode(rig.VFOMain)
	split, _ := d.srv.cmd.GetSplit()
	return result{records: []string{
		strconv.FormatUint(hz, 10), m.String(), strconv.Itoa(pb), strconv.Itoa(int(split)), "0",
	}}
}

func hGetRigInfo(d *dispatcher) result {
	caps := d.srv.st.Caps()
	return result{records: []string{"IC-910", strconv.Itoa(len(caps.Modes))}}
}

func hGetVfoList(d *dispatcher) result {
	return result{records: []string{"MAIN SUB A B"}}
}

func hGetModes(d *dispatcher) result {
	caps := d.srv.st.Caps()
	parts := make([]string, 0, len(caps.Modes))
	for _, m := range caps.Modes {
		parts = append(parts, m.String())
	}
	return result{records: []string{strings.Join(parts, " ")}}
}

func hGetModeBandwidths(d *dispatcher) result {
	caps := d.srv.st.Caps()
	parts := make([]string, 0, len(caps.Filters))
	for _, f := range caps.Filters {
		parts = append(parts, strconv.Itoa(f))
	}
	return result{records: []string{strings.Join(parts, " ")}}
}

// --- streaming commands (0xb0-0xba): no audio-over-CAT on IC-910 → ENIMPL (-4),
// the same answer upstream gives a rig without stream capability (PLAN §6.7). ---

func hStream(d *dispatcher) result { return result{err: rig.ErrNotImplemented} }

