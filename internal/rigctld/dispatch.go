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

	// vfo: V / v → SetVFO / GetVFO.
	"V":        {h: hSetVFO},
	"v":        {key: "vfo", get: true, h: hGetVFO},
	"set_vfo":  {h: hSetVFO},
	"get_vfo":  {key: "vfo", get: true, h: hGetVFO},

	// rit / xit: J/j, Z/z.
	"J":        {h: hSetRIT},
	"j":        {key: "rit", get: true, h: hGetRIT},
	"Z":        {h: hSetXIT},
	"z":        {key: "xit", get: true, h: hGetXIT},
	"set_rit":  {h: hSetRIT},
	"get_rit":  {key: "rit", get: true, h: hGetRIT},
	"set_xit":  {h: hSetXIT},
	"get_xit":  {key: "xit", get: true, h: hGetXIT},

	// split family: S/s (vfo), I/i (freq), X/x (mode).
	"S":        {h: hSetSplitVFO},
	"s":        {key: "split_vfo", get: true, h: hGetSplitVFO},
	"I":        {h: hSetSplitFreq},
	"i":        {key: "split_freq", get: true, h: hGetSplitFreq},
	"X":        {h: hSetSplitMode},
	"x":        {key: "split_mode", get: true, h: hGetSplitMode},
	"set_split_vfo":     {h: hSetSplitVFO},
	"get_split_vfo":     {key: "split_vfo", get: true, h: hGetSplitVFO},
	"set_split_freq":    {h: hSetSplitFreq},
	"get_split_freq":    {key: "split_freq", get: true, h: hGetSplitFreq},
	"set_split_mode":    {h: hSetSplitMode},
	"get_split_mode":    {key: "split_mode", get: true, h: hGetSplitMode},

	// transceive: A/a.
	"A":        {h: hSetTrn},
	"a":        {key: "trn", get: true, h: hGetTrn},
	"set_trn":  {h: hSetTrn},
	"get_trn":  {key: "trn", get: true, h: hGetTrn},

	// tuning step: N/n.
	"N":        {h: hSetTS},
	"n":        {key: "ts", get: true, h: hGetTS},
	"set_ts":   {h: hSetTS},
	"get_ts":   {key: "ts", get: true, h: hGetTS},

	// level / func: L/l, U/u.
	"L":        {h: hSetLevel},
	"l":        {key: "level", get: true, h: hGetLevel},
	"U":        {h: hSetFunc},
	"u":        {key: "func", get: true, h: hGetFunc},
	"set_level": {h: hSetLevel},
	"get_level": {key: "level", get: true, h: hGetLevel},
	"set_func":  {h: hSetFunc},
	"get_func":  {key: "func", get: true, h: hGetFunc},

	// vfo_op / scan: G/g.
	"G":        {h: hVFOOp},
	"vfo_op":   {h: hVFOOp},
	"g":        {h: hScan},
	"scan":     {h: hScan},

	// rptr shift/offs: R/r, O/o.
	"R":        {h: hSetRptrShift},
	"r":        {key: "rptr_shift", get: true, h: hGetRptrShift},
	"O":        {h: hSetRptrOffs},
	"o":        {key: "rptr_offs", get: true, h: hGetRptrOffs},
	"set_rptr_shift": {h: hSetRptrShift},
	"get_rptr_shift": {key: "rptr_shift", get: true, h: hGetRptrShift},
	"set_rptr_offs":  {h: hSetRptrOffs},
	"get_rptr_offs":  {key: "rptr_offs", get: true, h: hGetRptrOffs},

	// ctcss / dcs sql: C/c, 0x90/0x91, 0x92/0x93.
	"C":        {h: hSetCTCSS},
	"c":        {key: "ctcss", get: true, h: hGetCTCSS},
	"set_ctcss_tone": {h: hSetCTCSS},
	"get_ctcss_tone": {key: "ctcss", get: true, h: hGetCTCSS},
	"\x90":      {h: hSetCTCSSSQL},
	"set_ctcss_sql":  {h: hSetCTCSSSQL},
	"\x91":      {key: "ctcss_sql", get: true, h: hGetCTCSSSQL},
	"get_ctcss_sql":  {key: "ctcss_sql", get: true, h: hGetCTCSSSQL},
	"\x92":      {h: hSetDCSSQL},
	"set_dcs_sql":    {h: hSetDCSSQL},
	"\x93":      {key: "dcs_sql", get: true, h: hGetDCSSQL},
	"get_dcs_sql":    {key: "dcs_sql", get: true, h: hGetDCSSQL},

	// memory: E/e.
	"E":        {h: hSetMemCmd},
	"e":        {key: "mem", get: true, h: hGetMemCmd},
	"set_mem":  {h: hSetMemCmd},
	"get_mem":  {key: "mem", get: true, h: hGetMemCmd},

	// channel / bank: H/h, B.
	"H":        {h: hSetChannel},
	"set_channel": {h: hSetChannel},
	"h":        {key: "channel", get: true, h: hGetChannel},
	"get_channel": {key: "channel", get: true, h: hGetChannel},
	"B":        {h: hSetBank},
	"set_bank": {h: hSetBank},

	// antenna: Y/y.
	"Y":        {h: hSetAnt},
	"y":        {key: "ant", get: true, h: hGetAnt},
	"set_ant":  {h: hSetAnt},
	"get_ant":  {key: "ant", get: true, h: hGetAnt},

	// powerstat / dtmf / morse / info: 0x87/0x88, 0x89/0x8a, b/0xbb/0xbc, _.
	"\x87":      {h: hSetPowerstat},
	"set_powerstat": {h: hSetPowerstat},
	"\x88":      {key: "powerstat", get: true, h: hGetPowerstat},
	"get_powerstat": {key: "powerstat", get: true, h: hGetPowerstat},
	"\x89":      {h: hSendDTMF},
	"send_dtmf": {h: hSendDTMF},
	"\x8a":      {key: "dtmf_rx", get: true, h: hRecvDTMF},
	"recv_dtmf": {key: "dtmf_rx", get: true, h: hRecvDTMF},
	"b":        {h: hSendMorse},
	"send_morse": {h: hSendMorse},
	"\xbb":      {h: hStopMorse},
	"stop_morse": {h: hStopMorse},
	"\xbc":      {h: hWaitMorse},
	"wait_morse": {h: hWaitMorse},
	"_":        {key: "info", get: true, h: hGetInfo},
	"get_info": {key: "info", get: true, h: hGetInfo},

	// reset: *.
	"*":        {h: hResetCmd},
	"reset":    {h: hResetCmd},

	// power conversion helpers (ENIMPL on IC-910).
	"2":        {key: "power_mW", get: true, h: hPower2mW},
	"power2mW": {key: "power_mW", get: true, h: hPower2mW},
	"4":        {key: "power", get: true, h: hMW2power},
	"mW2power": {key: "power", get: true, h: hMW2power},

	// Daemon ops (T10): pause/halt, cache/twiddle no-ops, lock mode,
	// separator, vfo option + info queries, streaming (ENIMPL).
	"\x8c":       {h: hPause},
	"pause":    {h: hPause},
	"\xf1":       {h: hHalt},
	"halt":     {h: hHalt},
	"\x95":       {h: hSetCache},
	"set_cache":  {h: hSetCache},
	"\x96":       {key: "cache", get: true, h: hGetCache},
	"get_cache":  {key: "cache", get: true, h: hGetCache},
	"\x8d":       {h: hSetTwiddle},
	"set_twiddle": {h: hSetTwiddle},
	"\x8e":       {key: "twiddle", get: true, h: hGetTwiddle},
	"get_twiddle": {key: "twiddle", get: true, h: hGetTwiddle},
	"\xa2":       {h: hSetLockMode},
	"set_lock_mode": {h: hSetLockMode},
	"\xa3":       {key: "lock_mode", get: true, h: hGetLockMode},
	"get_lock_mode": {key: "lock_mode", get: true, h: hGetLockMode},
	"\xa0":       {h: hSetSeparator},
	"set_separator": {h: hSetSeparator},
	"\xa1":       {key: "separator", get: true, h: hGetSeparator},
	"get_separator": {key: "separator", get: true, h: hGetSeparator},
	"\xf2":       {h: hSetVfoOpt},
	"set_vfo_opt": {h: hSetVfoOpt},
	"\xf3":       {key: "vfo_info", get: true, h: hGetVfoInfo},
	"get_vfo_info": {key: "vfo_info", get: true, h: hGetVfoInfo},
	"\xf5":       {key: "rig_info", get: true, h: hGetRigInfo},
	"get_rig_info": {key: "rig_info", get: true, h: hGetRigInfo},
	"\xf4":       {key: "vfo_list", get: true, h: hGetVfoList},
	"get_vfo_list": {key: "vfo_list", get: true, h: hGetVfoList},
	"\xf6":       {key: "modes", get: true, h: hGetModes},
	"get_modes":  {key: "modes", get: true, h: hGetModes},
	"\xf7":       {key: "mode_bw", get: true, h: hGetModeBandwidths},
	"get_mode_bandwidths": {key: "mode_bw", get: true, h: hGetModeBandwidths},

	// password (exempt from its own gate).
	"\x98":       {h: hPassword},
	"password":   {h: hPassword},

	// streaming 0xb0-0xba → ENIMPL (-4) on IC-910 (no audio over CAT).
	"\xb0": {key: "stream_caps", get: true, h: hStream},
	"\xb1": {h: hStream},
	"\xb2": {h: hStream},
	"\xb3": {key: "stream_status", get: true, h: hStream},
	"\xb4": {h: hStream},
	"\xb5": {h: hStream},
	"\xb6": {h: hStream},
	"\xb7": {h: hStream},
	"\xb8": {key: "stream_meta", get: true, h: hStream},
	"\xb9": {h: hStream},
	"\xba": {key: "stream_list", get: true, h: hStream},

	// Handshake / info ops (daemon-only additions, PLAN.md §1.5).
	"chk_vfo":        {exempt: true, h: hChkVFO},
	"\xf0":           {exempt: true, h: hChkVFO},
	"dump_state":     {exempt: true, h: hDumpState},
	"\x8f":           {exempt: true, h: hDumpState},
	"dump_caps":      {h: hDumpCaps},
	"1":              {key: "caps", get: true, h: hDumpCaps},
	"hamlib_version": {h: hHamlibVersion},
	"\xa8":           {h: hHamlibVersion},
	"client_version": {h: hClientVersion},
	"\xa5":           {h: hClientVersion},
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
	if d.conn.lockMode {
		return result{err: errAccess("locked")} // \set_lock_mode suppresses mode changes (PLAN §1.5)
	}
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
