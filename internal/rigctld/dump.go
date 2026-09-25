package rigctld

import (
	"fmt"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// hamlibVersion pins the Hamlib-compatible version string reported by
// \hamlib_version and by the rigctld_version=/hamlib_version= fields of
// \dump_state. One constant, one value (PLAN.md §1.5).
const hamlibVersion = "5.0.3"

// rigModelIC910 is the Hamlib model number for the IC-910:
// RIG_MAKE_MODEL(RIG_ICOM, 44) = 3000 + 44 (Hamlib include/hamlib/riglist.h).
const rigModelIC910 = 3044

// Hamlib rmode_t bit values (include/hamlib/rig.h): CW=0x2, USB=0x4,
// LSB=0x8, FM=0x20. SSB|CW = 0xC; the IC-910 mode set is SSB|CW|FM = 0x2E.
const (
	hamModeCW  = 0x2
	hamModeUSB = 0x4
	hamModeLSB = 0x8
	hamModeFM  = 0x20

	modesSSBCW = hamModeUSB | hamModeLSB // 0xC
	modesIC910 = modesSSBCW | hamModeCW | hamModeFM // 0x2E
)

// ic910Band is one IC-910 frequency range with its TX power window in
// milliwatts (Hamlib rig_caps rx_range_list/tx_range_list, rigs/icom/ic910.c).
type ic910Band struct {
	startHz int64
	endHz   int64
	lowMW   int
	highMW  int
}

var ic910Bands = []ic910Band{
	{144_000_000, 148_000_000, 5, 100},
	{430_000_000, 450_000_000, 5, 100},
	{1240_000_000, 1300_000_000, 0, 0},
}

// ic910TuningSteps mirrors ic910_ts_sc_list (rigs/icom/icom.c): SSB|CW steps
// 1/10/50/100 Hz and FM steps 100 Hz .. 100 kHz.
var ic910TuningSteps = []struct {
	modes int
	ts    int64
}{
	{modesSSBCW, 1}, {modesSSBCW, 10}, {modesSSBCW, 50}, {modesSSBCW, 100},
	{hamModeFM, 100}, {hamModeFM, 5000}, {hamModeFM, 6250}, {hamModeFM, 10000},
	{hamModeFM, 12500}, {hamModeFM, 20000}, {hamModeFM, 25000}, {hamModeFM, 100000},
}

// ic910Filters is the IC-910 passband width list (normal/narrow per mode).
var ic910Filters = []struct {
	modes int
	width int64
}{
	{modesSSBCW, 2300},
	{hamModeCW, 600},
	{hamModeFM, 15000},
	{hamModeFM, 6000},
}

// commonCTCSSList is Hamlib's common_ctcss_list (src/tones.h), in tenths of
// Hz: the 50 standard CTCSS tones from 67.0 to 254.1. IC-910 caps use it;
// dcs_list is NULL upstream, so no dcs_list= line is emitted.
var commonCTCSSList = []int{
	670, 693, 719, 744, 770, 797, 825, 854, 885, 915,
	948, 974, 1000, 1035, 1072, 1109, 1148, 1188, 1230, 1273,
	1318, 1365, 1413, 1462, 1514, 1567, 1598, 1622, 1655, 1679,
	1713, 1738, 1773, 1799, 1835, 1862, 1899, 1928, 1966, 1995,
	2035, 2065, 2107, 2181, 2257, 2291, 2336, 2418, 2503, 2541,
}

// Hamlib setting bit indices (include/hamlib/rig.h) for the IC-910 func set
// (IC910_FUNC_ALL in rigs/icom/ic910.c): NB=1, COMP=2, VOX=3, TONE=4,
// TSQL=5, FBKIN=7, ANF=8, NR=9, AFC=25, SATMODE=26, SCOPE=27. The IC-910
// bandscope is exposed in this codebase via GetBandScope/SetBandScope rather
// than a rig.Func value, so the SCOPE bit is added here for upstream parity.
const (
	funcNB      = 1 << 1
	funcCOMP    = 1 << 2
	funcVOX     = 1 << 3
	funcTONE    = 1 << 4
	funcTSQL    = 1 << 5
	funcFBKIN   = 1 << 7
	funcANF     = 1 << 8
	funcNR      = 1 << 9
	funcAFC     = 1 << 25
	funcSATMODE = 1 << 26
	funcSCOPE   = 1 << 27

	// funcRESUME (RIG_FUNC_RESUME, bit 28) is in upstream has_set_func only.
	funcRESUME = 1 << 28
)

const ic910FuncBits = funcNB | funcCOMP | funcVOX | funcTONE | funcTSQL |
	funcFBKIN | funcANF | funcNR | funcAFC | funcSATMODE | funcSCOPE // 0xE0003BE

// Hamlib setting bit indices for the IC-910 level set (IC910_LEVEL_ALL):
// PREAMP=0, ATT=1, VOXDELAY=2, AF=3, RF=4, SQL=5, IF=6, NR=8, CWPITCH=11,
// RFPOWER=12, MICGAIN=13, KEYSPD=14, COMP=16, VOXGAIN=21, ANTIVOX=22.
const (
	lvlPREAMP   = 1 << 0
	lvlATT      = 1 << 1
	lvlVOXDELAY = 1 << 2
	lvlAF       = 1 << 3
	lvlRF       = 1 << 4
	lvlSQL      = 1 << 5
	lvlIF       = 1 << 6
	lvlNR       = 1 << 8
	lvlCWPITCH  = 1 << 11
	lvlRFPWR    = 1 << 12
	lvlMICGAIN  = 1 << 13
	lvlKEYSPD   = 1 << 14
	lvlCOMP     = 1 << 16
	lvlVOXGAIN  = 1 << 21
	lvlANTIVOX  = 1 << 22

	// lvlRAWSTR (RIG_LEVEL_RAWSTR, bit 26) is in upstream has_get_level only.
	lvlRAWSTR = 1 << 26
)

const ic910LevelBits = lvlPREAMP | lvlATT | lvlVOXDELAY | lvlAF | lvlRF |
	lvlSQL | lvlIF | lvlNR | lvlCWPITCH | lvlRFPWR | lvlMICGAIN | lvlKEYSPD |
	lvlCOMP | lvlVOXGAIN | lvlANTIVOX // 0x19B8FF

// hDumpState: `\dump_state` → the protocol-v1 fixed-position dump (tests/
// rigctl_parse.c dump_state). The key=value block from vfo_ops= through done
// is emitted ONLY when \chk_vfo was executed on this connection — upstream's
// 3.3-compatibility gate (rigctl_parse.c: `if (chk_vfo_executed)`). Exempt
// from RPRT/ERP/password like the other handshake ops.
func hDumpState(d *dispatcher) result {
	var b strings.Builder

	// Protocol version, model, deprecated itu_region (always 0).
	b.WriteString("1\n")
	fmt.Fprintf(&b, "%d\n", rigModelIC910)
	b.WriteString("0\n")

	// RX ranges: <startf> <endf> <modes> <low_power> <high_power> <vfo> <ant>.
	for _, band := range ic910Bands {
		fmt.Fprintf(&b, "%d %d 0x%x 0 0 0xff 0x0\n", band.startHz, band.endHz, modesIC910)
	}
	b.WriteString("0 0 0 0 0 0 0\n")

	// TX ranges: same shape, real power window in milliwatts.
	for _, band := range ic910Bands {
		fmt.Fprintf(&b, "%d %d 0x%x %d %d 0xff 0x0\n",
			band.startHz, band.endHz, modesIC910, band.lowMW, band.highMW)
	}
	b.WriteString("0 0 0 0 0 0 0\n")

	// Tuning steps: <modes> <ts>.
	for _, ts := range ic910TuningSteps {
		fmt.Fprintf(&b, "0x%x %d\n", ts.modes, ts.ts)
	}
	b.WriteString("0 0\n")

	// Filters: <modes> <width>.
	for _, f := range ic910Filters {
		fmt.Fprintf(&b, "0x%x %d\n", f.modes, f.width)
	}
	b.WriteString("0 0\n")

	// max_rit / max_xit / max_ifshift / announces (all zero for the IC-910).
	b.WriteString("0\n0\n0\n0\n")

	// preamp list, then attenuator list: "20 " + newline each.
	b.WriteString("20 \n")
	b.WriteString("20 \n")

	// Capability bitmasks (has_get/set func/level/parm).
	fmt.Fprintf(&b, "0x%x\n", ic910FuncBits)          // has_get_func
	fmt.Fprintf(&b, "0x%x\n", ic910FuncBits|funcRESUME) // has_set_func
	fmt.Fprintf(&b, "0x%x\n", ic910LevelBits|lvlRAWSTR) // has_get_level
	fmt.Fprintf(&b, "0x%x\n", ic910LevelBits)          // has_set_level
	b.WriteString("0x0\n") // has_get_parm (RIG_PARM_NONE upstream)
	b.WriteString("0x0\n") // has_set_parm (RIG_PARM_NONE upstream)

	if d.conn.chkVFO {
		// key=value block, emitted only after \chk_vfo on this connection.
		b.WriteString("vfo_ops=0x1f\n") // CPY|XCHG|FROM_VFO|TO_VFO|MCL (IC910_VFO_OPS)
		b.WriteString("ptt_type=0x1\n") // RIG_PTT_RIG (CAT PTT); IC-910 caps declare .ptt_type = RIG_PTT_RIG
		b.WriteString("targetable_vfo=0x0\n") // RIG_TARGETABLE_NONE (commented out in ic910.c)
		b.WriteString("has_set_vfo=1\n")      // ic9700_set_vfo upstream
		b.WriteString("has_get_vfo=0\n")      // no get_vfo upstream
		b.WriteString("has_set_freq=1\n")
		b.WriteString("has_get_freq=1\n")
		b.WriteString("has_set_conf=1\n")
		b.WriteString("has_get_conf=1\n")
		b.WriteString("has_power2mW=0\n") // no power2mW/mW2power upstream
		b.WriteString("has_mW2power=0\n")
		b.WriteString("has_get_ant=1\n")
		b.WriteString("has_set_ant=1\n")
		b.WriteString("timeout=1000\n")
		fmt.Fprintf(&b, "rig_model=%d\n", rigModelIC910)
		fmt.Fprintf(&b, "rigctld_version=%s\n", hamlibVersion)

		// ctcss_list= (common_ctcss_list; IC-910 has no dcs_list).
		b.WriteString("ctcss_list=")
		for _, t := range commonCTCSSList {
			fmt.Fprintf(&b, " %d.%d", t/10, t%10)
		}
		b.WriteString("\n")

		// level_gran=/parm_gran=: the IC-910 declares no non-zero granularity
		// entries on this surface — header lines with empty values.
		b.WriteString("level_gran=\n")
		b.WriteString("parm_gran=\n")

		fmt.Fprintf(&b, "rig_model=%d\n", rigModelIC910)
		fmt.Fprintf(&b, "hamlib_version=%s\n", hamlibVersion)
		b.WriteString("done\n")
	}

	return result{raw: b.String()}
}

// hDumpCaps: `\dump_caps` → human-readable capability dump (multi-line),
// terminated by RPRT 0 / OK per the response mode. The text is written
// verbatim — ERP does not reformat it, matching upstream where dump_caps
// writes directly to the client stream.
func hDumpCaps(d *dispatcher) result {
	caps := d.srv.st.Caps()

	var b strings.Builder
	fmt.Fprintf(&b, "RIG_MODEL: %d (IC-910)\n", rigModelIC910)
	b.WriteString("MODEL_NAME: IC-910\n")
	b.WriteString("MFG_NAME: Icom\n")
	fmt.Fprintf(&b, "VERSION: %s.2\n", hamlibVersion)
	b.WriteString("STATUS: STABLE\n")
	b.WriteString("RIG_TYPE: TRANSCEIVER\n")
	b.WriteString("PTT_TYPE: RIG_PTT_RIG\n")
	b.WriteString("DCD_TYPE: RIG_DCD_RIG\n")
	b.WriteString("PORT_TYPE: SERIAL (CI-V)\n")

	// Modes.
	var modes []string
	for _, m := range caps.Modes {
		modes = append(modes, m.String())
	}
	b.WriteString("MODES: " + strings.Join(modes, " ") + "\n")

	// Frequency ranges (rx/tx identical for the IC-910).
	var bands []string
	for _, band := range ic910Bands {
		bands = append(bands, fmt.Sprintf("%d-%d", band.startHz, band.endHz))
	}
	b.WriteString("FREQ_RANGES: " + strings.Join(bands, ", ") + "\n")

	// VFOs.
	var vfos []string
	for _, v := range caps.VFOSet {
		vfos = append(vfos, v.String())
	}
	b.WriteString("VFO_SET: " + strings.Join(vfos, " ") + "\n")

	// Memory channels.
	fmt.Fprintf(&b, "CHAN_LIST: %d-%d MEM, %d-%d EDGE, %d CALL\n",
		caps.MemChannelsMin, caps.MemChannelsMax,
		caps.EdgeChannels[0], caps.EdgeChannels[1], caps.CallChannel)

	// VFO ops (CPY|XCHG|FROM_VFO|TO_VFO|MCL).
	b.WriteString("VFO_OPS: CPY XCHG FROM_VFO TO_VFO MCL\n")

	// Functions and levels (CI-V sub-command names).
	var funcs []string
	for _, f := range caps.Funcs {
		funcs = append(funcs, funcName(f))
	}
	b.WriteString("FUNC: " + strings.Join(funcs, " ") + "\n")

	var levels []string
	for _, l := range caps.Levels {
		levels = append(levels, levelName(l))
	}
	b.WriteString("LEVEL: " + strings.Join(levels, " ") + "\n")

	// Tuning steps and filters.
	var ts []string
	for _, v := range caps.TuningSteps {
		ts = append(ts, fmt.Sprintf("%d", v))
	}
	b.WriteString("TUNING_STEPS: " + strings.Join(ts, ", ") + "\n")
	b.WriteString("FILTERS: 2300 (SSB/CW), 600 (CW), 15000/6000 (FM)\n")

	// Serial link.
	var rates []string
	for _, r := range caps.SerialRates {
		rates = append(rates, fmt.Sprintf("%d", r))
	}
	b.WriteString("SERIAL: " + strings.Join(rates, ", ") + " baud, 8N1, no handshake\n")

	// Timing.
	fmt.Fprintf(&b, "TIMEOUT: %d ms\nRETRY: %d\n",
		int(caps.Timeout.Milliseconds()), caps.Retries)

	// Preamp/attenuator.
	b.WriteString("PREAMP: 20 dB\nATTENUATOR: 20 dB\n")

	return result{raw: b.String(), terminator: true}
}

// funcName renders a rig.Func as its CI-V sub-command name for \dump_caps.
func funcName(f rig.Func) string {
	switch f {
	case rig.FuncPAMP:
		return "PAMP"
	case rig.FuncAGC:
		return "AGC"
	case rig.FuncNB:
		return "NB"
	case rig.FuncAPF:
		return "APF"
	case rig.FuncNR:
		return "NR"
	case rig.FuncANF:
		return "ANF"
	case rig.FuncTONE:
		return "TONE"
	case rig.FuncTSQL:
		return "TSQL"
	case rig.FuncCOMP:
		return "COMP"
	case rig.FuncVOX:
		return "VOX"
	case rig.FuncBKIN:
		return "BKIN"
	case rig.FuncAFC:
		return "AFC"
	case rig.FuncDIAL_LK:
		return "DIAL_LK"
	case rig.FuncSATM:
		return "SATMODE"
	default:
		return fmt.Sprintf("FUNC(%d)", int(f))
	}
}

// levelName renders a rig.Level as its CI-V sub-command name for \dump_caps.
func levelName(l rig.Level) string {
	switch l {
	case rig.LvlAF:
		return "AF"
	case rig.LvlRF:
		return "RF"
	case rig.LvlSQL:
		return "SQL"
	case rig.LvlIF:
		return "IF"
	case rig.LvlAPF:
		return "APF"
	case rig.LvlNR:
		return "NR"
	case rig.LvlCWPitch:
		return "CWPITCH"
	case rig.LvlRFPwr:
		return "RFPOWER"
	case rig.LvlMicGain:
		return "MICGAIN"
	case rig.LvlKeySpd:
		return "KEYSPD"
	case rig.LvlNotchF:
		return "NOTCHF"
	case rig.LvlComp:
		return "COMP"
	case rig.LvlVOXGain:
		return "VOXGAIN"
	case rig.LvlAntiVox:
		return "ANTIVOX"
	case rig.LvlContrast:
		return "CONTRAST"
	case rig.LvlBright:
		return "BRIGHT"
	default:
		return fmt.Sprintf("LVL(%d)", int(l))
	}
}
