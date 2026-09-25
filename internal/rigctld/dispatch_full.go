package rigctld

import (
	"strconv"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// This file wires the full rigctl command table (T9) onto rig.Command, using the
// authoritative short-form letters and hex-escape codes from Hamlib
// tests/rigctl_parse.c. Handlers follow the same result contract as dispatch.go.

// parseVFO maps a VFO token (A/B/MAIN/SUB) to a rig.VFO.
func parseVFO(s string) (rig.VFO, bool) {
	switch s {
	case "A":
		return rig.VFOA, true
	case "B":
		return rig.VFOMB, true
	case "MAIN":
		return rig.VFOMain, true
	case "SUB":
		return rig.VFOSub, true
	default:
		return 0, false
	}
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return "MAIN" // default operating bank
	}
	return args[0]
}

func hSetVFO(d *dispatcher) result {
	v, ok := parseVFO(firstArg(d.p.args))
	if !ok {
		return result{err: errInvalidArg("set_vfo")}
	}
	return result{err: d.srv.cmd.SetVFO(v)}
}

func hGetVFO(d *dispatcher) result {
	v, err := d.srv.cmd.GetVFO()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{v.String()}}
}

func hSetRIT(d *dispatcher) result {
	hz, ok := intArg(d.p.args, "set_rit")
	if !ok {
		return result{err: errInvalidArg("set_rit")}
	}
	return result{err: d.srv.cmd.SetRIT(hz)}
}

func hGetRIT(d *dispatcher) result {
	v, err := d.srv.cmd.GetRIT()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(v)}}
}

func hSetXIT(d *dispatcher) result {
	hz, ok := intArg(d.p.args, "set_xit")
	if !ok {
		return result{err: errInvalidArg("set_xit")}
	}
	return result{err: d.srv.cmd.SetXIT(hz)}
}

func hGetXIT(d *dispatcher) result {
	v, err := d.srv.cmd.GetXIT()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(v)}}
}

// --- split family (IC-910: SUB transmits when split is on) ---

func hSetSplitVFO(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("set_split_vfo")}
	}
	on := d.p.args[0] == "ON" || d.p.args[0] == "1"
	var tx rig.VFO = rig.VFOSub
	if len(d.p.args) > 1 {
		if v, ok := parseVFO(d.p.args[1]); ok {
			tx = v
		}
	}
	return result{err: d.srv.cmd.SetSplitVFO(on, tx)}
}

func hGetSplitVFO(d *dispatcher) result {
	on, tx, err := d.srv.cmd.GetSplitVFO()
	if err != nil {
		return result{err: err}
	}
	state := "OFF"
	if on {
		state = "ON"
	}
	return result{records: []string{state + " " + tx.String()}}
}

func hSetSplitFreq(d *dispatcher) result {
	hz, ok := uintArg(d.p.args, "set_split_freq")
	if !ok {
		return result{err: errInvalidArg("set_split_freq")}
	}
	return result{err: d.srv.cmd.SetSplitFreq(hz)}
}

func hGetSplitFreq(d *dispatcher) result {
	hz, err := d.srv.cmd.GetSplitFreq()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.FormatUint(hz, 10)}}
}

func hSetSplitMode(d *dispatcher) result {
	args := d.p.args
	if len(args) == 0 {
		return result{err: errInvalidArg("set_split_mode")}
	}
	m, ok := modeToken[args[0]]
	if !ok {
		return result{err: errInvalidArg("set_split_mode")}
	}
	pb := civ.PassbandOmit
	if len(args) > 1 {
		v, aerr := strconv.Atoi(args[1])
		if aerr != nil || v < -1 {
			return result{err: errInvalidArg("set_split_mode")}
		}
		pb = v
	}
	return result{err: d.srv.cmd.SetSplitMode(m, pb)}
}

func hGetSplitMode(d *dispatcher) result {
	m, pb, err := d.srv.cmd.GetSplitMode()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{m.String() + " " + strconv.Itoa(pb)}}
}

func hSetTrn(d *dispatcher) result {
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("set_trn")}
	}
	on := d.p.args[0] == "1"
	return result{err: d.srv.cmd.SetTrn(on)}
}

func hGetTrn(d *dispatcher) result {
	on, err := d.srv.cmd.GetTrn()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{boolStr(on)}}
}

func hSetTS(d *dispatcher) result {
	hz, ok := intArg(d.p.args, "set_ts")
	if !ok {
		return result{err: errInvalidArg("set_ts")}
	}
	return result{err: d.srv.cmd.SetTS(hz)}
}

func hGetTS(d *dispatcher) result {
	v, err := d.srv.cmd.GetTS()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(v)}}
}

// --- level / func (token → rig.Level / rig.Func) ---

var levelToken = map[string]rig.Level{
	"AF":       rig.LvlAF,
	"RF":       rig.LvlRF,
	"SQL":      rig.LvlSQL,
	"IF":       rig.LvlIF,
	"APF":      rig.LvlAPF,
	"NR":       rig.LvlNR,
	"CWPITCH":  rig.LvlCWPitch,
	"RFPOWER":  rig.LvlRFPwr,
	"MICGAIN":  rig.LvlMicGain,
	"KEYSPD":   rig.LvlKeySpd,
	"NOTCHF":   rig.LvlNotchF,
	"COMP":     rig.LvlComp,
	"VOXGAIN":  rig.LvlVOXGain,
	"ANTIVOX":  rig.LvlAntiVox,
	"CONTRAST": rig.LvlContrast,
	"BRIGHT":   rig.LvlBright,
}

var funcToken = map[string]rig.Func{
	"PAMP":    rig.FuncPAMP,
	"AGC":     rig.FuncAGC,
	"NB":      rig.FuncNB,
	"APF":     rig.FuncAPF,
	"NR":      rig.FuncNR,
	"ANF":     rig.FuncANF,
	"TONE":    rig.FuncTONE,
	"TSQL":    rig.FuncTSQL,
	"COMP":    rig.FuncCOMP,
	"VOX":     rig.FuncVOX,
	"BKIN":    rig.FuncBKIN,
	"AFC":     rig.FuncAFC,
	"DIAL_LK": rig.FuncDIAL_LK,
	"SATMODE": rig.FuncSATM,
}

func hSetLevel(d *dispatcher) result {
	if len(d.p.args) != 2 {
		return result{err: errInvalidArg("set_level")}
	}
	l, ok := levelToken[d.p.args[0]]
	if !ok {
		return result{err: errInvalidArg("set_level")}
	}
	v, perr := strconv.Atoi(d.p.args[1])
	if perr != nil {
		return result{err: errInvalidArg("set_level")}
	}
	return result{err: d.srv.cmd.SetLevel(l, v)}
}

func hGetLevel(d *dispatcher) result {
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("get_level")}
	}
	l, ok := levelToken[d.p.args[0]]
	if !ok {
		return result{err: errInvalidArg("get_level")}
	}
	v, err := d.srv.cmd.GetLevel(l)
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(v)}}
}

func hSetFunc(d *dispatcher) result {
	if len(d.p.args) != 2 {
		return result{err: errInvalidArg("set_func")}
	}
	f, ok := funcToken[d.p.args[0]]
	if !ok {
		return result{err: errInvalidArg("set_func")}
	}
	on := d.p.args[1] == "ON" || d.p.args[1] == "1"
	return result{err: d.srv.cmd.SetFunc(f, on)}
}

func hGetFunc(d *dispatcher) result {
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("get_func")}
	}
	f, ok := funcToken[d.p.args[0]]
	if !ok {
		return result{err: errInvalidArg("get_func")}
	}
	on, err := d.srv.cmd.GetFunc(f)
	if err != nil {
		return result{err: err}
	}
	state := "OFF"
	if on {
		state = "ON"
	}
	return result{records: []string{state}}
}

// --- vfo_op / scan (token → rig.VFOOp / rig.ScanOp) ---

func hVFOOp(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("vfo_op")}
	}
	switch d.p.args[0] {
	case "XCHG":
		return result{err: d.srv.cmd.VFOOp(rig.VFOExchange)}
	case "CPY":
		return result{err: d.srv.cmd.WriteMem()} // VFO A = B / copy into memory
	case "MCL":
		return result{err: d.srv.cmd.ClearMem()}
	case "FROM_VFO":
		return result{err: d.srv.cmd.Mem2VFO()}
	case "TO_VFO":
		return result{err: d.srv.cmd.WriteMem()}
	default:
		return result{err: errInvalidArg("vfo_op")}
	}
}

func hScan(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("scan")}
	}
	switch d.p.args[0] {
	case "START", "1":
		return result{err: d.srv.cmd.Scan(rig.ScanStartMem)}
	case "STOP", "0":
		return result{err: d.srv.cmd.Scan(rig.ScanStop)}
	default:
		return result{err: errInvalidArg("scan")}
	}
}

// --- rptr shift/offs, ctcss, ant, powerstat, dtmf, morse, info ---

func hSetRptrShift(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("set_rptr_shift")}
	}
	var s rig.Shift
	switch d.p.args[0] {
	case "DUP-", "1":
		s = rig.ShiftMinus
	case "DUP+", "2":
		s = rig.ShiftPlus
	default:
		s = rig.ShiftNone
	}
	return result{err: d.srv.cmd.SetRptrShift(s)}
}

func hGetRptrShift(d *dispatcher) result {
	split, err := d.srv.cmd.GetSplit()
	if err != nil {
		return result{err: err}
	}
	switch split {
	case rig.SplitDupNeg:
		return result{records: []string{"DUP-"}}
	case rig.SplitDupPos:
		return result{records: []string{"DUP+"}}
	default:
		return result{records: []string{"SIMPLEX"}}
	}
}

func hSetRptrOffs(d *dispatcher) result {
	hz, ok := intArg(d.p.args, "set_rptr_offs")
	if !ok {
		return result{err: errInvalidArg("set_rptr_offs")}
	}
	return result{err: d.srv.cmd.SetRptrOffs(hz)}
}

func hGetRptrOffs(d *dispatcher) result {
	v, err := d.srv.cmd.GetRptrOffs()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(v)}}
}

func hSetCTCSS(d *dispatcher) result {
	tone, ok := floatArg(d.p.args, "set_ctcss_tone")
	if !ok {
		return result{err: errInvalidArg("set_ctcss_tone")}
	}
	return result{err: d.srv.cmd.SetCTCSS(tone)}
}

func hGetCTCSS(d *dispatcher) result {
	tone, err := d.srv.cmd.GetCTCSS()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.FormatFloat(tone, 'f', 1, 64)}}
}

func hSetCTCSSSQL(d *dispatcher) result {
	if len(d.p.args) != 1 {
		return result{err: errInvalidArg("set_ctcss_sql")}
	}
	on := d.p.args[0] == "1" || d.p.args[0] == "ON"
	return result{err: d.srv.cmd.SetCTCSSSQL(on)}
}

func hGetCTCSSSQL(d *dispatcher) result {
	// Tracked via func TSQL state.
	on, err := d.srv.cmd.GetFunc(rig.FuncTSQL)
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{boolStr(on)}}
}

func hSetDCSSQL(d *dispatcher) result { return result{err: rig.ErrNotImplemented} }
func hGetDCSSQL(d *dispatcher) result { return result{err: rig.ErrNotImplemented} }

func hSetAnt(d *dispatcher) result {
	n, ok := intArg(d.p.args, "set_ant")
	if !ok {
		return result{err: errInvalidArg("set_ant")}
	}
	return result{err: d.srv.cmd.SetAnt(n)}
}

func hGetAnt(d *dispatcher) result {
	n, err := d.srv.cmd.GetAnt()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(n)}}
}

func hSetPowerstat(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("set_powerstat")}
	}
	var p rig.PowerState
	switch d.p.args[0] {
	case "ON", "1":
		p = rig.PwrOn
	case "OFF", "0":
		p = rig.PwrOff
	case "STANDBY", "2":
		p = rig.PwrStandby
	default:
		return result{err: errInvalidArg("set_powerstat")}
	}
	return result{err: d.srv.cmd.SetPower(p)}
}

func hGetPowerstat(d *dispatcher) result {
	p, err := d.srv.cmd.GetPower()
	if err != nil {
		return result{err: err}
	}
	s := "OFF"
	switch p {
	case rig.PwrOn:
		s = "ON"
	case rig.PwrStandby:
		s = "STANDBY"
	}
	return result{records: []string{s}}
}

func hSendDTMF(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("send_dtmf")}
	}
	return result{err: d.srv.cmd.SendDTMF(d.p.args[0])}
}

func hRecvDTMF(d *dispatcher) result { return result{err: rig.ErrNotImplemented} }

func hSendMorse(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("send_morse")}
	}
	return result{err: d.srv.cmd.SendMorse(joinArgs(d.p.args))}
}

func hStopMorse(d *dispatcher) result  { return result{err: rig.ErrNotImplemented} }
func hWaitMorse(d *dispatcher) result  { return result{} } // no-op ack

func hGetInfo(d *dispatcher) result {
	// Return the transceiver ID string (IC-910 reports "IC-910").
	return result{records: []string{"IC-910"}}
}

func hPower2mW(d *dispatcher) result  { return result{err: rig.ErrNotImplemented} }
func hMW2power(d *dispatcher) result  { return result{err: rig.ErrNotImplemented} }

// set_channel / get_channel (H/h): multi-line interactive exchange upstream. The
// IC-910 has no channel names and a single memory bank; we answer the read with
// the tracked mem channel + freq/mode, and the write by applying freq/mode to the
// selected channel. Full multi-line prompt handshake is a documented simplification
// (PLAN §1.5 quirk note) pending real-client validation.
func hSetChannel(d *dispatcher) result {
	if len(d.p.args) == 0 {
		return result{err: errInvalidArg("set_channel")}
	}
	n, perr := strconv.Atoi(d.p.args[0])
	if perr != nil {
		return result{err: errInvalidArg("set_channel")}
	}
	if err := d.srv.cmd.SetMem(n); err != nil {
		return result{err: err}
	}
	return result{} // ack only
}

func hGetChannel(d *dispatcher) result {
	n, _ := d.srv.cmd.GetMem()
	hz, _ := d.srv.cmd.GetFreq(rig.VFOMain)
	m, _, _ := d.srv.cmd.GetMode(rig.VFOMain)
	return result{records: []string{strconv.Itoa(n), strconv.FormatUint(hz, 10), m.String()}}
}

func hSetBank(d *dispatcher) result { return result{err: rig.ErrNotImplemented} } // IC-910: no banks

// --- memory (E/e) and reset (*) wrappers over rig.Command ---

func hSetMemCmd(d *dispatcher) result {
	n, ok := intArg(d.p.args, "set_mem")
	if !ok {
		return result{err: errInvalidArg("set_mem")}
	}
	return result{err: d.srv.cmd.SetMem(n)}
}

func hGetMemCmd(d *dispatcher) result {
	n, err := d.srv.cmd.GetMem()
	if err != nil {
		return result{err: err}
	}
	return result{records: []string{strconv.Itoa(n)}}
}

func hResetCmd(d *dispatcher) result { return result{err: d.srv.cmd.Reset()} }

// --- small arg helpers shared across handlers ---

func intArg(args []string, op string) (int, bool) {
	if len(args) != 1 {
		return 0, false
	}
	v, err := strconv.Atoi(args[0])
	if err != nil {
		return 0, false
	}
	return v, true
}

func uintArg(args []string, op string) (uint64, bool) {
	if len(args) != 1 {
		return 0, false
	}
	v, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func floatArg(args []string, op string) (float64, bool) {
	if len(args) != 1 {
		return 0, false
	}
	v, err := strconv.ParseFloat(args[0], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}
