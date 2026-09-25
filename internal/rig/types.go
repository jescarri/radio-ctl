package rig

import (
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// VFO identifies the active receiver/transmitter bank. Values mirror the
// CI-V C_SET_VFO sub-command bytes where applicable.
type VFO int

const (
	VFOA    VFO = 0x00 // VFO A (S_VFO_A).
	VFOMB   VFO = 0x01 // VFO B (S_VFO_B).
	VFOMain VFO = 0xD0 // MAIN VFO (S_VFO_MAIN).
	VFOSub  VFO = 0xD1 // SUB VFO (S_VFO_SUB).
	VFOMem  VFO = 0x80 // Memory channel mode (no direct C_SET_VFO sub; selected via C_SET_MEM).
)

// String returns the human-readable VFO name.
func (v VFO) String() string {
	switch v {
	case VFOA:
		return "A"
	case VFOMB:
		return "B"
	case VFOMain:
		return "MAIN"
	case VFOSub:
		return "SUB"
	case VFOMem:
		return "MEM"
	default:
		return fmt.Sprintf("VFO(0x%02X)", int(v))
	}
}

// vfoSub maps a VFO to its C_SET_VFO sub-command byte. VFOMem has no direct
// sub (memory mode is entered with C_SET_MEM); it returns false.
func (v VFO) vfoSub() (byte, bool) {
	switch v {
	case VFOA:
		return civ.S_VFO_A, true
	case VFOMB:
		return civ.S_VFO_B, true
	case VFOMain:
		return civ.S_VFO_MAIN, true
	case VFOSub:
		return civ.S_VFO_SUB, true
	default:
		return 0, false
	}
}

// SplitMode is a C_CTL_SPL sub-command (S_SPL_*).
type SplitMode int

const (
	SplitOff     SplitMode = civ.S_SPL_OFF     // Split off.
	SplitOn      SplitMode = civ.S_SPL_ON      // Split on.
	SplitSimplex SplitMode = civ.S_SPL_SIMPLEX // Simplex.
	SplitDupNeg  SplitMode = civ.S_SPL_DUP_NEG // Duplex minus.
	SplitDupPos  SplitMode = civ.S_SPL_DUP_POS // Duplex plus.
)

// valid reports whether the split mode is one of the IC-910 S_SPL_* subs.
func (s SplitMode) valid() bool {
	switch s {
	case SplitOff, SplitOn, SplitSimplex, SplitDupNeg, SplitDupPos:
		return true
	}
	return false
}

// Func is a C_CTL_FUNC sub-command (S_FUNC_*).
type Func int

const (
	FuncPAMP    Func = civ.S_FUNC_PAMP    // Preamp.
	FuncAGC     Func = civ.S_FUNC_AGC     // AGC.
	FuncNB      Func = civ.S_FUNC_NB      // Noise blanker.
	FuncAPF     Func = civ.S_FUNC_APF     // APF.
	FuncNR      Func = civ.S_FUNC_NR      // Noise reducer.
	FuncANF     Func = civ.S_FUNC_ANF     // ANF.
	FuncTONE    Func = civ.S_FUNC_TONE    // CTCSS tone output.
	FuncTSQL    Func = civ.S_FUNC_TSQL    // Tone SQL.
	FuncCOMP    Func = civ.S_FUNC_COMP    // Compressor.
	FuncVOX     Func = civ.S_FUNC_VOX     // VOX.
	FuncBKIN    Func = civ.S_FUNC_BKIN    // Break-in.
	FuncAFC     Func = civ.S_FUNC_AFC     // AFC.
	FuncDIAL_LK Func = civ.S_FUNC_DIAL_LK // Dial lock.
	FuncSATM    Func = civ.S_FUNC_SATM    // Satellite mode (legacy func path).
)

// valid reports whether the function is a known S_FUNC_* sub.
func (f Func) valid() bool {
	switch f {
	case FuncPAMP, FuncAGC, FuncNB, FuncAPF, FuncNR, FuncANF, FuncTONE,
		FuncTSQL, FuncCOMP, FuncVOX, FuncBKIN, FuncAFC, FuncDIAL_LK, FuncSATM:
		return true
	}
	return false
}

// Level is a C_CTL_LVL sub-command (S_LV_*).
type Level int

const (
	LvlAF       Level = civ.S_LV_AF       // Audio filter.
	LvlRF       Level = civ.S_LV_RF       // RF output.
	LvlSQL      Level = civ.S_LV_SQL      // Squelch level.
	LvlIF       Level = civ.S_LV_IF       // IF shift.
	LvlAPF      Level = civ.S_LV_APF      // APF.
	LvlNR       Level = civ.S_LV_NR       // Noise reducer.
	LvlCWPitch  Level = civ.S_LV_CWPITCH  // CW pitch.
	LvlRFPwr    Level = civ.S_LV_RFPWR    // RF power.
	LvlMicGain  Level = civ.S_LV_MICGAIN  // Microphone gain.
	LvlKeySpd   Level = civ.S_LV_KEYSPD   // Key speed.
	LvlNotchF   Level = civ.S_LV_NOTCHF   // Notch filter frequency.
	LvlComp     Level = civ.S_LV_COMP     // Compressor.
	LvlVOXGain  Level = civ.S_LV_VOXGAIN  // VOX gain.
	LvlAntiVox  Level = civ.S_LV_ANTIVOX  // Anti-VOX.
	LvlContrast Level = civ.S_LV_CONTRAST // Display contrast.
	LvlBright   Level = civ.S_LV_BRIGHT   // Display brightness.
)

// valid reports whether the level is a known S_LV_* sub.
func (l Level) valid() bool {
	switch l {
	case LvlAF, LvlRF, LvlSQL, LvlIF, LvlAPF, LvlNR, LvlCWPitch, LvlRFPwr,
		LvlMicGain, LvlKeySpd, LvlNotchF, LvlComp, LvlVOXGain, LvlAntiVox,
		LvlContrast, LvlBright:
		return true
	}
	return false
}

// Meter is a C_RD_SQSM sub-command (S_METER_*).
type Meter int

const (
	MeterSQL  Meter = civ.S_METER_SQL  // Squelch.
	MeterSML  Meter = civ.S_METER_SML  // Signal meter low.
	MeterRFML Meter = civ.S_METER_RFML // RF meter low.
	MeterSWR  Meter = civ.S_METER_SWR  // SWR.
	MeterALC  Meter = civ.S_METER_ALC  // ALC.
	MeterCOMP Meter = civ.S_METER_COMP // Compressor.
)

// valid reports whether the meter is a known S_METER_* sub.
func (m Meter) valid() bool {
	switch m {
	case MeterSQL, MeterSML, MeterRFML, MeterSWR, MeterALC, MeterCOMP:
		return true
	}
	return false
}

// PowerState is a C_SET_PWR sub-command (S_PWR_*).
type PowerState int

const (
	PwrOff     PowerState = civ.S_PWR_OFF     // RF off.
	PwrOn      PowerState = civ.S_PWR_ON      // RF on.
	PwrStandby PowerState = civ.S_PWR_STANDBY // Standby.
)

// valid reports whether the power state is a known S_PWR_* sub.
func (p PowerState) valid() bool {
	switch p {
	case PwrOff, PwrOn, PwrStandby:
		return true
	}
	return false
}

// ScanOp is a C_CTL_SCAN sub-command (S_SCAN_*).
type ScanOp int

const (
	ScanStop       ScanOp = civ.S_SCAN_STOP       // Stop scan.
	ScanStartMem   ScanOp = civ.S_SCAN_START_MEM  // Start memory scan.
	ScanProg       ScanOp = civ.S_SCAN_PROG       // Program scan.
	ScanResumeOff  ScanOp = civ.S_SCAN_RESUME_OFF // Resume off.
	ScanResumeOn   ScanOp = civ.S_SCAN_RESUME_ON  // Resume on.
)

// valid reports whether the scan op is a known S_SCAN_* sub.
func (s ScanOp) valid() bool {
	switch s {
	case ScanStop, ScanStartMem, ScanProg, ScanResumeOff, ScanResumeOn:
		return true
	}
	return false
}

// VFOOp selects or manipulates the active VFO via C_SET_VFO.
type VFOOp int

const (
	VFOSelectA    VFOOp = 0 // Select VFO A.
	VFOSelectB    VFOOp = 1 // Select VFO B.
	VFOSelectMain VFOOp = 2 // Select MAIN.
	VFOSelectSub  VFOOp = 3 // Select SUB.
	VFOExchange   VFOOp = 4 // Exchange MAIN/SUB (S_VFO_XCHG).
)

// vfoOpSub maps a VFOOp to its C_SET_VFO sub-command byte.
func (op VFOOp) vfoOpSub() (byte, bool) {
	switch op {
	case VFOSelectA:
		return civ.S_VFO_A, true
	case VFOSelectB:
		return civ.S_VFO_B, true
	case VFOSelectMain:
		return civ.S_VFO_MAIN, true
	case VFOSelectSub:
		return civ.S_VFO_SUB, true
	case VFOExchange:
		return civ.S_VFO_XCHG, true
	default:
		return 0, false
	}
}

// Shift is the repeater shift direction (CTCSS/DCS context).
type Shift int

const (
	ShiftNone Shift = iota // No shift.
	ShiftMinus             // Down / minus shift.
	ShiftPlus              // Up / plus shift.
)

// SatMem is one IC-910H satellite memory channel (C_CTL_MEM SATMEM).
type SatMem struct {
	Freq uint64   // Hz.
	Mode civ.Mode // Operating mode.
}

// MemEntry is one tracked memory channel (D4/D10): a frequency + mode, or a
// blank/empty channel. The IC-910 stores these per channel; we mirror them in
// the authoritative cache for JSON import/export and structured reads.
type MemEntry struct {
	Channel int      `json:"channel"`
	Freq    uint64   `json:"freq_hz"`
	Mode    civ.Mode `json:"mode,omitempty"`
	Blank   bool     `json:"blank"` // true when the channel is empty/unused.
}

// SatellitePair is the uplink/downlink pairing for satellite operation (D2).
// Convention: downlink = the frequency you receive (satellite transmit),
// mapped to VFO A; uplink = the frequency you transmit, mapped to VFO B.
type SatellitePair struct {
	DownlinkHz   uint64   // Hz, receive (VFO A).
	DownlinkMode civ.Mode
	UplinkHz     uint64   // Hz, transmit (VFO B).
	UplinkMode   civ.Mode
}
