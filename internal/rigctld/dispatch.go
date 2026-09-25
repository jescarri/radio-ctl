package rigctld

import (
	"strconv"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// dispatcher carries the per-line context a handler needs: the server (for
// the shared Command surface and caps), the per-connection state, and the
// parsed line.
type dispatcher struct {
	srv  *Server
	conn *connection
	p    parsedLine
}

// result is a handler's outcome. Exactly one of raw / records+err applies:
//   - raw non-empty: write verbatim; terminator=true appends the RPRT 0/OK
//     line afterwards (\dump_caps), otherwise no terminator (exempt
//     handshake ops like \chk_vfo and \dump_state, which end in `done`).
//   - otherwise: records are the get-command value line(s); err drives the
//     RPRT/OK-ERR terminator via errCode.
type result struct {
	raw        string
	terminator bool // raw + this: append the success terminator after the text
	records    []string
	err        error
}

// tableEntry binds a command token (short or long form) to its handler.
type tableEntry struct {
	key    string // ERP record key (e.g. "freq"); "" for set/exempt commands
	get    bool   // true when the command emits value line(s) before RPRT
	exempt bool   // true for handshake ops exempt from RPRT/ERP/password
	h      func(d *dispatcher) result
}

// table is the rigctld command dispatch table. T7 wires the engine-proving
// subset; the full §1.5 command table and dump_state/dump_caps handshakes
// slot in here in follow-up tasks without changing the engine.
var table = map[string]tableEntry{
	// freq: f / F <hz> → GetFreq / SetFreq.
	"f":        {key: "freq", get: true, h: hGetFreq},
	"F":        {h: hSetFreq},
	"get_freq": {key: "freq", get: true, h: hGetFreq},
	"set_freq": {h: hSetFreq},

	// mode: m / M <mode> [pb] → GetMode / SetMode.
	"m":        {key: "mode", get: true, h: hGetMode},
	"M":        {h: hSetMode},
	"get_mode": {key: "mode", get: true, h: hGetMode},
	"set_mode": {h: hSetMode},

	// ptt: T / t 0|1 → SetPTT / GetPTT. (rigctl_parse.c: 'T'=set_ptt,
	// 't'=get_ptt.) SetPTT is PTTPolicy-gated upstream of this surface — the
	// server never bypasses the gate.
	"t":       {key: "ptt", get: true, h: hGetPTT},
	"T":       {h: hSetPTT},
	"get_ptt": {key: "ptt", get: true, h: hGetPTT},
	"set_ptt": {h: hSetPTT},

	// parm: P / p → set_parm/get_parm. IC-910 declares no parms (has_*_parm=0),
	// so these return ENIMPL (-4) — the same answer upstream gives such a rig.
	"p":       {h: hNotImplemented},
	"P":       {h: hNotImplemented},
	"get_parm": {h: hNotImplemented},
	"set_parm": {h: hNotImplemented},

	// dcs code: D / d → set_dcs_code/get_dcs_code (rigctl_parse.c 'D'/'d').
	"D":       {h: hSetDCS},
	"d":       {key: "dcs", get: true, h: hGetDCS},
	"set_dcs_code": {h: hSetDCS},
	"get_dcs_code": {key: "dcs", get: true, h: hGetDCS},

	// dcd: byte 0x8b → GetDCD (rigctl_parse.c 0x8b=get_dcd; poll-only).
	"\x8b":      {key: "dcd", get: true, h: hGetDCD},
	"get_dcd":   {key: "dcd", get: true, h: hGetDCD},

	// Handshake / info ops (daemon-only additions, PLAN.md §1.5).
	"chk_vfo":        {exempt: true, h: hChkVFO},
	"dump_state":     {exempt: true, h: hDumpState},
	"dump_caps":      {h: hDumpCaps},
	"hamlib_version": {h: hHamlibVersion},
	"client_version": {h: hClientVersion},
}

// vfoAndArgs splits a leading VFO-mode token off the arg list (see
// splitVfoToken for the protocol rationale).
func (d *dispatcher) vfoAndArgs() (rig.VFO, []string) {
	return splitVfoToken(d.p.args)
}

// hGetFreq: `f [vfo]` → value line with integer Hz (PLAN.md §1.5: "integer
// Hz on get").
func hGetFreq(d *dispatcher) result {
	vfo, _ := d.vfoAndArgs()
	hz, err := d.srv.cmd.GetFreq(vfo)
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.FormatUint(hz, 10)}}
}

// hSetFreq: `F [vfo] <hz>` — VFO token after the command when present
// (PLAN.md §1.5), then exactly one decimal-Hz frequency arg.
func hSetFreq(d *dispatcher) result {
	vfo, args := splitVfoToken(d.p.args)
	if len(args) != 1 {
		return result{err: errInvalidArg("set_freq")}
	}
	hz, perr := strconv.ParseUint(args[0], 10, 64)
	if perr != nil {
		return result{err: errInvalidArg("set_freq")}
	}
	return result{err: d.srv.cmd.SetFreq(vfo, hz)}
}

// modeToken maps the case-sensitive Hamlib mode strings (PLAN.md §1.5) to
// CI-V mode bytes. Validation against rig.Caps() happens in hSetMode.
var modeToken = map[string]civ.Mode{
	"LSB": civ.ModeLSB,
	"USB": civ.ModeUSB,
	"CW":  civ.ModeCW,
	"FM":  civ.ModeFM,
}

// hGetMode: `m [vfo]` → value line `<MODE> <passband>` (Hamlib get_mode
// shape; passband -1 when the rig reports none).
func hGetMode(d *dispatcher) result {
	vfo, _ := d.vfoAndArgs()
	m, pb, err := d.srv.cmd.GetMode(vfo)
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{m.String() + " " + strconv.Itoa(pb)}}
}

// hSetMode: `M [vfo] <mode> [pb]` — VFO-mode daemons insert the VFO token
// after the command (PLAN.md §1.5). Mode token is a case-sensitive Hamlib
// string; passband -1 means "do not change". The mode must be in
// rig.Caps().Modes or the command fails EINVAL before touching the wire.
func hSetMode(d *dispatcher) result {
	args := d.p.args
	vfo, args := splitVfoToken(args)
	if len(args) == 0 {
		return result{err: errInvalidArg("set_mode")}
	}
	m, ok := modeToken[args[0]]
	if !ok {
		return result{err: errInvalidArg("set_mode")}
	}
	if !capsHasMode(d.srv.st.Caps(), m) {
		return result{err: errInvalidArg("set_mode")}
	}
	pb := civ.PassbandOmit // -1: no change
	if len(args) > 1 {
		v, aerr := strconv.Atoi(args[1])
		if aerr != nil || v < -1 {
			return result{err: errInvalidArg("set_mode")}
		}
		pb = v
	}
	if len(args) > 2 {
		return result{err: errInvalidArg("set_mode")}
	}
	return result{err: d.srv.cmd.SetMode(vfo, m, pb)}
}

// splitVfoToken peels a leading VFO-mode token off the arg list. Accepted
// tokens (upstream VFO-mode daemons insert them after the command):
//
//	A    → rig.VFOA     (VFO A)
//	B    → rig.VFOMB    (VFO B)
//	MAIN → rig.VFOMain  (MAIN bank — also the default when no token is given)
//	SUB  → rig.VFOSub   (SUB bank)
//	MEM  → rig.VFOMem   (memory channel; memory entry itself goes via set_mem)
//
// Without a token the command targets the main operating bank — IC-910's
// active bank is MAIN (rig.VFOMain).
func splitVfoToken(args []string) (rig.VFO, []string) {
	if len(args) > 0 {
		switch args[0] {
		case "A":
			return rig.VFOA, args[1:]
		case "B":
			return rig.VFOMB, args[1:]
		case "MAIN":
			return rig.VFOMain, args[1:]
		case "SUB":
			return rig.VFOSub, args[1:]
		case "MEM":
			return rig.VFOMem, args[1:]
		}
	}
	return rig.VFOMain, args
}

// hGetPTT: `p` → value line 0|1.
func hGetPTT(d *dispatcher) result {
	on, err := d.srv.cmd.GetPTT()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{boolStr(on)}}
}

// hSetPTT: `P 0|1`. Routed through rig.Command.SetPTT so the PTTPolicy gate
// applies (hard constraint); a blocked decision surfaces as RPRT -9.
func hSetPTT(d *dispatcher) result {
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("set_ptt")}
	}
	switch d.p.args[0] {
	case "0":
		return result{err: d.srv.cmd.SetPTT(false)}
	case "1":
		return result{err: d.srv.cmd.SetPTT(true)}
	default:
		return result{err: errInvalidArg("set_ptt")}
	}
}

// hGetDCD: byte 0x8b → value line 0|1 (squelch condition, poll-only per
// PLAN.md §1.5).
func hGetDCD(d *dispatcher) result {
	on, err := d.srv.cmd.GetDCD()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{boolStr(on)}}
}

// hSetDCS: `D <code>` → SetDCS (rigctl_parse.c 'D'=set_dcs_code). D6: the code
// is a DTCS index; the rig layer validates range.
func hSetDCS(d *dispatcher) result {
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("set_dcs_code")}
	}
	code, perr := strconv.Atoi(d.p.args[0])
	if perr != nil {
		return result{err: errInvalidArg("set_dcs_code")}
	}
	return result{err: d.srv.cmd.SetDCS(code)}
}

// hGetDCS: `d` → value line with the DTCS code (rigctl_parse.c 'd'=get_dcs_code).
func hGetDCS(d *dispatcher) result {
	code, err := d.srv.cmd.GetDCS()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(code)}}
}

// hNotImplemented answers commands the IC-910 does not support with ENIMPL (-4),
// matching upstream's answer for a rig without the capability (PLAN.md §6).
func hNotImplemented(*dispatcher) result {
	return result{err: rig.ErrNotImplemented}
}

// hChkVFO: `\chk_vfo` → bare `0` (VFO-mode daemon), exempt from RPRT/ERP/
// password — the first handshake step clients send (PLAN.md §1.5). Executing
// it arms the per-connection chk_vfo gate that controls whether \dump_state
// emits its key=value block (upstream 3.3-compatibility behavior).
func hChkVFO(d *dispatcher) result {
	d.conn.chkVFO = true
	return result{raw: "0\n"}
}

// hHamlibVersion: `\hamlib_version` → protocol version string + RPRT 0.
// The pinned value lives in hamlibVersion (dump.go), shared with the
// dump_state version fields.
func hHamlibVersion(*dispatcher) result {
	return result{records: []string{hamlibVersion + " (radio-ctl rigctld engine)"}}
}

// hClientVersion: `\client_version` → client protocol version + RPRT 0.
func hClientVersion(*dispatcher) result {
	return result{records: []string{"1"}}
}

// capsHasMode reports whether m is declared in the rig's capability set
// (rig.Caps().Modes) — mode token validation per PLAN.md §1.5.
func capsHasMode(caps rig.Caps, m civ.Mode) bool {
	for _, v := range caps.Modes {
		if v == m {
			return true
		}
	}
	return false
}

// errInvalidArg is the parse/arg-level EINVAL (Hamlib code 1). It carries a
// message for stderr logging; errCode maps it to RIG_EINVAL by default.
type errInvalidArg string

func (e errInvalidArg) Error() string {
	return "rigctld: " + string(e) + ": invalid argument"
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
