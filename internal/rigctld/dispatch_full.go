package rigctld

import (
	"math"
	"strconv"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Handlers for the rig commands. Each mirrors the declare_proto_rig function
// of the same name in tests/rigctl_parse.c: argument parsing with the same
// sscanf semantics (CHKSCN1ARG → EINVAL), the same rig_* call, and the same
// output records. Commands the IC-910 backend lacks return what rig.c returns
// for a missing backend function (ENAVAIL).

func hNotAvail(*call) int   { return rENAVAIL }
func hDeprecated(*call) int { return rEDEPREC }
func hWaitMorse(*call) int  { return rOK } // rig_wait_morse succeeds when idle
func hStream(c *call) int   { return streamRC(c) }
func hSetIntNotAvail(c *call) int {
	if _, ok := scanInt(c.a1); !ok {
		return rEINVAL
	}
	return rENAVAIL
}
func hSetUnsignedNotAvail(c *call) int {
	if _, ok := scanUint(c.a1); !ok {
		return rEINVAL
	}
	return rENAVAIL
}

// streamRC: upstream serves UDP audio streams only in extended-response mode;
// the IC-910 has no audio over CAT, so there is nothing to stream.
func streamRC(c *call) int {
	if !c.ext() {
		return rEPROTO
	}
	return rENAVAIL
}

// --- frequency / mode / VFO ------------------------------------------------

func hSetFreq(c *call) int {
	f, ok := parseFreq(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetFreq(c.vfo, uint64(math.Round(f))))
}

func hGetFreq(c *call) int {
	hz, err := c.s.GetFreq(c.vfo)
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.FormatUint(hz, 10))
	return rOK
}

// modeList is rig_sprintf_mode(mode_list): " CW USB LSB FM" (Hamlib prints
// each set bit with a leading space, in bit order).
const modeList = " CW USB LSB FM"

// parseMode is rig_parse_mode followed by rig2icom_mode for the IC-910:
// packet modes map onto their base mode, names the radio has no code for
// return ok=false (the radio would NAK them: ERJCTED), and unknown strings
// are RIG_MODE_NONE (rig_set_mode then keeps the current mode).
func parseMode(s string) (m rig.Mode, reject bool) {
	switch s {
	case "PKTUSB":
		return civ.ModeUSB, false
	case "PKTLSB":
		return civ.ModeLSB, false
	case "PKTFM":
		return civ.ModeFM, false
	case "AM", "CWR", "RTTYR", "WFM", "AMS", "FM-D", "PKTAM", "FMN", "PKTFMN", "AMN", "PSK", "PSKR", "DSTAR", "P25", "DPMR", "DCR", "NXDN-VN", "NXDN-N":
		return rig.ModeNone, true
	}
	if m, ok := rig.ParseMode(s); ok {
		return m, false
	}
	return rig.ModeNone, false
}

func hSetMode(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", modeList)
		return rOK
	}
	if c.srv.lockMode() {
		return rOK // rig_set_mode is a silent no-op while locked
	}
	m, reject := parseMode(c.a1)
	width, ok := scanInt(c.a2)
	if !ok {
		return rEINVAL
	}
	if reject {
		return -int(rig.ERJCTED)
	}
	return rc(c.s.SetMode(c.vfo, m, width))
}

func hGetMode(c *call) int {
	m, w, err := c.s.GetMode(c.vfo)
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), rig.ModeName(m))
	c.field(c.e.argName(2), strconv.Itoa(w))
	return rOK
}

// vfoList is rig_sprintf_vfo(vfo_list) for the IC-910.
const vfoList = "VFOA VFOB SubA SubB MainA MainB Sub Main MEM "

func hSetVFO(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", vfoList)
		return rOK
	}
	v := rig.ParseVFO(c.a1)
	if v == rig.VFONone || !isHamlibVFOName(c.a1) {
		c.conn.in.discardLine() // upstream drains the rest of the line
		return rEINVAL
	}
	return rc(c.s.SetVFO(v))
}

// isHamlibVFOName rejects the radio-ctl API aliases (A/B/MAIN/SUB) that
// rig_parse_vfo does not know.
func isHamlibVFOName(s string) bool {
	switch s {
	case "A", "B", "MAIN", "SUB":
		return false
	}
	return true
}

// --- split ------------------------------------------------------------------

func hSetSplitFreq(c *call) int {
	f, ok := parseFreq(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetSplitFreq(uint64(math.Round(f))))
}

func hGetSplitFreq(c *call) int {
	hz, err := c.s.GetSplitFreq()
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.FormatUint(hz, 10))
	return rOK
}

func hSetSplitMode(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", modeList)
		return rOK
	}
	m, reject := parseMode(c.a1)
	width, ok := scanInt(c.a2)
	if !ok {
		return rEINVAL
	}
	if reject {
		return -int(rig.ERJCTED)
	}
	return rc(c.s.SetSplitMode(m, width))
}

func hGetSplitMode(c *call) int {
	m, w, err := c.s.GetSplitMode()
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), rig.ModeName(m))
	c.field(c.e.argName(2), strconv.Itoa(w))
	return rOK
}

func hSetSplitFreqMode(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", modeList)
		return rOK
	}
	f, ok := parseFreq(c.a1)
	if !ok {
		return rEINVAL
	}
	m, reject := parseMode(c.a2)
	width, ok := scanInt(c.a3)
	if !ok {
		return rEINVAL
	}
	if reject {
		return -int(rig.ERJCTED)
	}
	if err := c.s.SetSplitFreq(uint64(math.Round(f))); err != nil {
		return rc(err)
	}
	return rc(c.s.SetSplitMode(m, width))
}

func hGetSplitFreqMode(c *call) int {
	hz, err := c.s.GetSplitFreq()
	if err != nil {
		return rc(err)
	}
	m, w, err := c.s.GetSplitMode()
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.FormatUint(hz, 10))
	c.field(c.e.argName(2), rig.ModeName(m))
	c.field(c.e.argName(3), strconv.Itoa(w))
	return rOK
}

func hSetSplitVFO(c *call) int {
	split, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	if c.a2 == "?" {
		c.printf("%s\n", vfoList)
		return rOK
	}
	tx := rig.ParseVFO(c.a2)
	if tx == rig.VFONone || !isHamlibVFOName(c.a2) {
		return rEINVAL
	}
	return rc(c.s.SetSplitVFO(c.vfo, rig.Split(split), tx))
}

func hGetSplitVFO(c *call) int {
	split, tx := c.srv.rig.GetSplitVFO()
	c.field(c.e.argName(1), strconv.Itoa(int(split)))
	c.field(c.e.argName(2), tx.String())
	return rOK
}

// --- tuning step ----------------------------------------------------------------

func hSetTS(c *call) int {
	if c.a1 == "?" {
		parts := make([]string, 0, len(rig.TuningSteps))
		for _, ts := range rig.TuningSteps {
			parts = append(parts, strconv.Itoa(ts.Hz))
		}
		c.printf("%s\n", strings.Join(parts, ", "))
		return rOK
	}
	ts, ok := scanUint(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetTS(int(ts)))
}

func hGetTS(c *call) int {
	ts, err := c.s.GetTS()
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.Itoa(ts))
	return rOK
}

// --- levels / funcs / parms -----------------------------------------------------

func levelNames(set bool) string {
	var b strings.Builder
	for _, l := range rig.Levels() {
		if (set && l.Set) || (!set && l.Get) {
			b.WriteString(l.Name)
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func funcNames(set bool) string {
	var b strings.Builder
	for _, f := range rig.Funcs() {
		if set || f.Get {
			b.WriteString(f.Name)
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func hSetLevel(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", levelNames(true))
		return rOK
	}
	if !rig.HasSetLevel(c.a1) {
		return rENAVAIL // no such level (rig_ext_lookup fails too)
	}
	var val rig.Value
	isFloat := false
	for _, l := range rig.Levels() {
		if l.Name == c.a1 {
			isFloat = l.Float
		}
	}
	if isFloat {
		f, ok := parseFloat(c.a2)
		if !ok {
			return rEINVAL
		}
		val.F = f
	} else {
		i, ok := scanInt(c.a2)
		if !ok {
			return rEINVAL
		}
		val.I = i
	}
	return rc(c.s.SetLevel(c.vfo, c.a1, val))
}

func hGetLevel(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", levelNames(false))
		return rOK
	}
	if !rig.HasGetLevel(c.a1) {
		return rEINVAL
	}
	v, err := c.s.GetLevel(c.vfo, c.a1)
	if err != nil {
		return rc(err)
	}
	isFloat := false
	for _, l := range rig.Levels() {
		if l.Name == c.a1 {
			isFloat = l.Float
		}
	}
	// No "Level Value: " key even in ERP mode (upstream prints it only for
	// the interactive prompt).
	if isFloat {
		c.out.WriteString(fmtG(float64(v.F)))
	} else {
		c.out.WriteString(strconv.Itoa(v.I))
	}
	c.out.WriteByte(c.sep())
	return rOK
}

func hSetFunc(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", funcNames(true))
		return rOK
	}
	if !rig.HasSetFunc(c.a1) {
		return rENAVAIL
	}
	st, ok := scanInt(c.a2)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetFunc(c.vfo, c.a1, st != 0))
}

func hGetFunc(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", funcNames(false))
		return rOK
	}
	if !rig.HasGetFunc(c.a1) {
		return rEINVAL
	}
	on, err := c.s.GetFunc(c.vfo, c.a1)
	if err != nil {
		return rc(err)
	}
	c.out.WriteString(boolStr(on))
	c.out.WriteByte(c.sep())
	return rOK
}

// The IC-910 declares no parms: listings are empty and every name is unknown.
func hSetParm(c *call) int {
	if c.a1 == "?" {
		c.printf("\n")
		return rOK
	}
	return rEINVAL
}

func hGetParm(c *call) int {
	if c.a1 == "?" {
		c.printf("\n")
		return rOK
	}
	return rEINVAL
}

// --- memory / ops / scan ------------------------------------------------------

func hSetMem(c *call) int {
	ch, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetMem(c.vfo, ch))
}

func hVFOOp(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", "CPY XCHG FROM_VFO TO_VFO MCL ")
		return rOK
	}
	op := rig.ParseVFOOp(c.a1)
	if op == 0 {
		return rEINVAL
	}
	return rc(c.s.VFOOp(c.vfo, op))
}

func hScan(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", "MEM ")
		return rOK
	}
	op := rig.ParseScan(c.a1)
	ch, ok := scanInt(c.a2)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.Scan(c.vfo, op, ch))
}

// --- repeater / tones ----------------------------------------------------------

func hSetRptrShift(c *call) int {
	return rc(c.s.SetRptrShift(c.vfo, rig.ParseShift(c.a1)))
}

func hSetRptrOffs(c *call) int {
	offs, ok := scanUint(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetRptrOffs(c.vfo, int(offs)))
}

func hGetRptrOffs(c *call) int {
	hz, err := c.s.GetRptrOffs(c.vfo)
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.Itoa(hz))
	return rOK
}

func hSetCTCSSTone(c *call) int {
	t, ok := scanUint(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetCTCSSTone(c.vfo, int(t)))
}

func hGetCTCSSTone(c *call) int {
	t, err := c.s.GetCTCSSTone(c.vfo)
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.Itoa(t))
	return rOK
}

func hSetCTCSSSql(c *call) int {
	t, ok := scanUint(c.a1)
	if !ok {
		return rEINVAL
	}
	return rc(c.s.SetCTCSSSql(c.vfo, int(t)))
}

func hGetCTCSSSql(c *call) int {
	t, err := c.s.GetCTCSSSql(c.vfo)
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), strconv.Itoa(t))
	return rOK
}

// --- PTT / DCD / antenna / power ------------------------------------------------

func hSetPTT(c *call) int {
	v, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	switch v {
	case 0, 1, 2, 3: // OFF, ON, ON_MIC, ON_DATA
	default:
		return rEINVAL
	}
	return rc(c.s.SetPTT(v != 0))
}

func hGetPTT(c *call) int {
	on, err := c.s.GetPTT()
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), boolStr(on))
	return rOK
}

func hGetDCD(c *call) int {
	open, err := c.s.GetDCD()
	if err != nil {
		return rc(err)
	}
	c.field(c.e.argName(1), boolStr(open))
	return rOK
}

func hSetAnt(c *call) int {
	if _, ok := scanInt(c.a1); !ok {
		return rEINVAL
	}
	if _, ok := scanInt(c.a2); !ok {
		return rEINVAL
	}
	return rENAVAIL
}

func hGetAnt(c *call) int {
	if _, ok := scanInt(c.a1); !ok {
		return rEINVAL
	}
	return rENAVAIL
}

// hGetPowerstat: the IC-910 backend has no get_powerstat, so rig.c reports
// RIG_POWER_ON.
func hGetPowerstat(c *call) int {
	c.field(c.e.argName(1), "1")
	return rOK
}

func hGetInfo(c *call) int {
	c.field(c.e.argName(1), "None") // rig_get_info returns NULL for the IC-910
	return rOK
}

// --- power conversion (rig.c generic tables for the IC-910 tx ranges) ----------

func maxPowerMW(hz float64) (int, bool) {
	for _, r := range rig.TxRanges {
		if hz >= float64(r.Start) && hz <= float64(r.End) {
			return r.HighMW, true
		}
	}
	return 0, false
}

func hPower2mW(c *call) int {
	p, ok := parseFloat(c.a1)
	if !ok {
		return rEINVAL
	}
	f, ok := parseFreq(c.a2)
	if !ok {
		return rEINVAL
	}
	max, ok := maxPowerMW(f)
	if !ok {
		return rEINVAL
	}
	c.label(c.e.argName(4))
	c.printf("%d%c", int(p*float32(max)), c.sep())
	return rOK
}

func hMW2power(c *call) int {
	mw, ok := scanUint(c.a1)
	if !ok {
		return rEINVAL
	}
	f, ok := parseFreq(c.a2)
	if !ok {
		return rEINVAL
	}
	max, ok := maxPowerMW(f)
	if !ok || max == 0 {
		return rEINVAL
	}
	c.label(c.e.argName(4))
	p := float32(mw) / float32(max)
	if p > 1 {
		p = 1
	}
	c.printf("%s%c", fmtF(float64(p)), c.sep())
	return rOK
}

// --- channels -----------------------------------------------------------------

// hSetChannel: the IC-910 declares empty mem_caps, so upstream reads no
// channel fields from the client and rig_set_channel's generic emulation has
// nothing to write. Channel programming is available through the HTTP memory
// API instead; here only the channel number is validated.
func hSetChannel(c *call) int {
	if len(c.a1) > 0 && c.a1[0] >= '0' && c.a1[0] <= '9' {
		ch, ok := scanInt(c.a1)
		if !ok {
			return rEINVAL
		}
		if ch < rig.MemFirst || ch > rig.CallChan {
			return rECONF
		}
		return rENIMPL
	}
	return rECONF // no mem_caps for a VFO channel
}

// hGetChannel emulates rig_get_channel's generic path: with read_only set it
// reads the current VFO without switching to memory mode; otherwise it selects
// memory mode and the channel first (and restores the VFO afterwards).
func hGetChannel(c *call) int {
	var ch int
	vfo := rig.VFOMem
	if len(c.a1) > 0 && c.a1[0] >= '0' && c.a1[0] <= '9' {
		v, ok := scanInt(c.a1)
		if !ok {
			return rEINVAL
		}
		ch = v
	} else {
		vfo = rig.ParseVFO(c.a1)
	}
	ro, ok := scanInt(c.a2)
	if !ok {
		return rEINVAL
	}
	prev := c.srv.rig.CurrentVFO()
	if ro == 0 && vfo == rig.VFOMem {
		if err := c.s.SetVFO(rig.VFOMem); err != nil {
			return rc(err)
		}
		if err := c.s.SetMem(rig.VFOCurr, ch); err != nil {
			return rc(err)
		}
	}
	hz, _ := c.s.GetFreq(rig.VFOCurr)
	m, w, _ := c.s.GetMode(rig.VFOCurr)
	offs, _ := c.s.GetRptrOffs(rig.VFOCurr)
	tone, _ := c.s.GetCTCSSTone(rig.VFOCurr)
	tsql, _ := c.s.GetCTCSSSql(rig.VFOCurr)
	levels := map[string]rig.Value{}
	for _, l := range rig.Levels() {
		if l.Set {
			v, _ := c.s.GetLevel(rig.VFOCurr, l.Name)
			levels[l.Name] = v
		}
	}
	if ro == 0 && vfo == rig.VFOMem && prev != rig.VFOCurr {
		_ = c.s.SetVFO(prev)
	}
	dumpChan(c, ch, vfo, hz, m, w, offs, tone, tsql, levels)
	return rOK
}

// dumpChan is rigctl_parse.c dump_chan for the fields the IC-910 fills.
func dumpChan(c *call, ch int, vfo rig.VFO, hz uint64, m rig.Mode, w, offs, tone, tsql int, levels map[string]rig.Value) {
	c.printf("Channel: %d, Name: '%s'\n", ch, "")
	c.printf("VFO: %s, Antenna: %d, Split: %s\n", vfo.String(), 0, "OFF")
	c.printf("Freq:   %s\tMode:   %s\tWidth:   %s\n", sprintfFreq(float64(hz)), rig.ModeName(m), sprintfFreq(float64(w)))
	c.printf("txFreq: %s\ttxMode: %s\ttxWidth: %s\n", sprintfFreq(0), "", sprintfFreq(0))
	plus := ""
	if offs > 0 {
		plus = "+"
	}
	c.printf("Shift: %s, Offset: %s%s, ", "None", plus, sprintfFreq(float64(offs)))
	c.printf("Step: %s, ", sprintfFreq(0))
	c.printf("RIT: %s%s, ", "", sprintfFreq(0))
	c.printf("XIT: %s%s\n", "", sprintfFreq(0))
	c.printf("CTCSS: %d.%dHz, ", tone/10, tone%10)
	c.printf("CTCSSsql: %d.%dHz, ", tsql/10, tsql%10)
	c.printf("DCS: %d.%d, ", 0, 0)
	c.printf("DCSsql: %d.%d\n", 0, 0)
	c.printf("Functions: \n")
	c.printf("Levels:")
	first := true
	for _, l := range rig.Levels() {
		if !l.Set {
			continue
		}
		if !first {
			c.printf(",\t")
		}
		first = false
		v := levels[l.Name]
		if l.Float {
			c.printf(" %s: %s%%", l.Name, fmtG(100*float64(v.F)))
		} else {
			c.printf(" %s: %d", l.Name, v.I)
		}
	}
	c.printf("\n")
}

// --- raw CI-V -----------------------------------------------------------------

// decodeBinary is decode_binary_command: hex bytes written as x00 xff,
// \0x00\0xff, x00ff or x00xff.
func decodeBinary(cmd string) ([]byte, bool) {
	var out []byte
	p := cmd
	for {
		p = strings.TrimLeft(p, " \t\n\r\v\f")
		if p == "" {
			break
		}
		switch {
		case strings.HasPrefix(p, `\0x`) || strings.HasPrefix(p, `\0X`):
			p = p[3:]
		case p[0] == 'x' || p[0] == 'X':
			p = p[1:]
		default:
			return nil, false
		}
		n := 0
		for len(p) >= 2 && isHex(p[0]) && isHex(p[1]) {
			v, _ := strconv.ParseUint(p[:2], 16, 8)
			out = append(out, byte(v))
			p = p[2:]
			n++
		}
		if n == 0 {
			return nil, false
		}
		if p != "" && !isSpace(p[0]) && p[0] != '\\' && p[0] != 'x' && p[0] != 'X' {
			return nil, false
		}
	}
	return out, len(out) > 0
}

func isHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// hSendCmd: send_cmd / send_cmd_rx for an ICOM rig — the argument is a raw
// CI-V frame in hex; the reply frame is printed as \0xFE\0xFE… followed by its
// length (the "binary" branch upstream). The transmit interlock still applies.
func hSendCmd(c *call) int {
	if c.a1 == "" {
		return rEINVAL
	}
	frame, ok := decodeBinary(c.a1)
	if !ok {
		return rEINVAL
	}
	reply, err := c.s.SendRaw(frame)
	if err != nil {
		return rc(err)
	}
	if c.ext() {
		c.out.WriteString(c.e.argName(2))
		c.out.WriteString(": ")
	}
	var b strings.Builder
	for _, x := range reply {
		b.WriteString(`\0x`)
		b.WriteString(strings.ToUpper(strconv.FormatUint(uint64(x)|0x100, 16)[1:]))
	}
	c.printf("%s %d\n", b.String(), len(reply))
	return rOK
}

// hSendRaw (\send_raw) is the newer raw interface; for CI-V it behaves like
// send_cmd with the command in the second argument.
func hSendRaw(c *call) int {
	c.a1 = c.a2
	return hSendCmd(c)
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
