package rig

import (
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// VFO uses Hamlib's vfo_t bit values (include/hamlib/rig.h) so the rigctld
// surface maps names and masks one-to-one.
type VFO uint32

const (
	VFONone  VFO = 0
	VFOA     VFO = 1 << 0
	VFOB     VFO = 1 << 1
	VFOOther VFO = 1 << 5
	VFOSubA  VFO = 1 << 21
	VFOSubB  VFO = 1 << 22
	VFOMainA VFO = 1 << 23
	VFOMainB VFO = 1 << 24
	VFOSub   VFO = 1 << 25
	VFOMain  VFO = 1 << 26
	VFOVFO   VFO = 1 << 27
	VFOMem   VFO = 1 << 28
	VFOCurr  VFO = 1 << 29
	vfoTXFlg VFO = 1 << 30
	VFOTX    VFO = vfoTXFlg | VFOCurr
	VFORX    VFO = VFOCurr
	VFOAll   VFO = 0xffffffff
)

// IC910VFOs is the IC-910 VFO list (Hamlib IC910_VFO_ALL) = 0x17e00003.
const IC910VFOs = VFOA | VFOB | VFOMain | VFOSub | VFOMem | VFOMainA | VFOMainB | VFOSubA | VFOSubB

// vfoNames mirrors Hamlib src/misc.c vfo_str[] in order (lookup is first-match
// both ways, so "1" parses to VFOA but VFOA prints as "VFOA").
var vfoNames = []struct {
	v VFO
	s string
}{
	{VFOA, "VFOA"}, {VFOB, "VFOB"}, {1 << 2, "VFOC"}, {VFOCurr, "currVFO"},
	{VFOMem, "MEM"}, {VFOVFO, "VFO"}, {VFOTX, "TX"}, {VFORX, "RX"},
	{VFOMain, "Main"}, {VFOMainA, "MainA"}, {VFOMainB, "MainB"}, {1 << 31, "MainC"},
	{VFOSub, "Sub"}, {VFOSubA, "SubA"}, {VFOSubB, "SubB"}, {1 << 3, "SubC"},
	{VFONone, "None"}, {VFOOther, "otherVFO"}, {VFOAll, "AllVFOs"}, {VFOA, "1"},
}

// String returns the Hamlib name (rig_strvfo); unknown values print "".
func (v VFO) String() string {
	for _, n := range vfoNames {
		if n.v == v {
			return n.s
		}
	}
	return ""
}

// ParseVFO parses a Hamlib VFO name (rig_parse_vfo, case-sensitive). Unknown
// names return VFONone. The legacy radio-ctl spellings A/B/MAIN/SUB are also
// accepted for the HTTP API.
func ParseVFO(s string) VFO {
	for _, n := range vfoNames {
		if n.s == s {
			return n.v
		}
	}
	switch strings.ToUpper(s) {
	case "A":
		return VFOA
	case "B":
		return VFOB
	case "MAIN":
		return VFOMain
	case "SUB":
		return VFOSub
	}
	return VFONone
}

// Mode is a CI-V mode; ModeNone marks "no mode" (blank memory, unset split).
type Mode = civ.Mode

// ModeNone is the "no mode" value (Hamlib RIG_MODE_NONE, printed as "").
const ModeNone Mode = 0xFF

// Hamlib rmode_t bits for the modes the IC-910 can use.
const (
	HamModeCW   = 0x2
	HamModeUSB  = 0x4
	HamModeLSB  = 0x8
	HamModeRTTY = 0x10
	HamModeFM   = 0x20
	HamModeCWR  = 0x80
)

// ModeName is the Hamlib mode string (rig_strrmode).
func ModeName(m Mode) string {
	switch m {
	case civ.ModeLSB:
		return "LSB"
	case civ.ModeUSB:
		return "USB"
	case civ.ModeCW:
		return "CW"
	case civ.ModeRTTY:
		return "RTTY"
	case civ.ModeFM:
		return "FM"
	}
	return ""
}

// ParseMode parses a Hamlib mode string (rig_parse_mode, case-sensitive).
// ok is false for names this radio cannot use.
func ParseMode(s string) (Mode, bool) {
	switch s {
	case "LSB":
		return civ.ModeLSB, true
	case "USB":
		return civ.ModeUSB, true
	case "CW":
		return civ.ModeCW, true
	case "RTTY":
		return civ.ModeRTTY, true
	case "FM":
		return civ.ModeFM, true
	}
	return ModeNone, false
}

// Passband constants (Hamlib RIG_PASSBAND_NORMAL / RIG_PASSBAND_NOCHANGE).
const (
	PassbandNormal   = 0
	PassbandNoChange = -1
)

// Split is the split state as Hamlib reports it.
type Split int

const (
	SplitOff Split = 0
	SplitOn  Split = 1
)

// Shift is the repeater shift (rptr_shift_t).
type Shift int

const (
	ShiftNone  Shift = 0
	ShiftMinus Shift = 1
	ShiftPlus  Shift = 2
)

// ShiftName is Hamlib rig_strptrshift.
func (s Shift) String() string {
	switch s {
	case ShiftMinus:
		return "-"
	case ShiftPlus:
		return "+"
	}
	return "None"
}

// ParseShift is Hamlib rig_parse_rptr_shift: "+" and "-" (anything else is
// no shift).
func ParseShift(s string) Shift {
	switch s {
	case "+":
		return ShiftPlus
	case "-":
		return ShiftMinus
	}
	return ShiftNone
}

// VFOOp is a Hamlib vfo_op_t bit.
type VFOOp uint32

const (
	OpCPY     VFOOp = 0x1
	OpXCHG    VFOOp = 0x2
	OpFromVFO VFOOp = 0x4
	OpToVFO   VFOOp = 0x8
	OpMCL     VFOOp = 0x10
)

// IC910VFOOps is the IC-910 vfo_ops mask (CPY|XCHG|FROM_VFO|TO_VFO|MCL).
const IC910VFOOps = OpCPY | OpXCHG | OpFromVFO | OpToVFO | OpMCL

var vfoOpNames = []struct {
	op VFOOp
	s  string
}{
	{OpCPY, "CPY"}, {OpXCHG, "XCHG"}, {OpFromVFO, "FROM_VFO"}, {OpToVFO, "TO_VFO"}, {OpMCL, "MCL"},
	{0x20, "UP"}, {0x40, "DOWN"}, {0x80, "BAND_UP"}, {0x100, "BAND_DOWN"},
	{0x200, "LEFT"}, {0x400, "RIGHT"}, {0x800, "TUNE"}, {0x1000, "TOGGLE"},
}

func (op VFOOp) String() string {
	for _, n := range vfoOpNames {
		if n.op == op {
			return n.s
		}
	}
	return ""
}

// ParseVFOOp is Hamlib rig_parse_vfo_op (0 when unknown).
func ParseVFOOp(s string) VFOOp {
	for _, n := range vfoOpNames {
		if n.s == s {
			return n.op
		}
	}
	return 0
}

// ScanOp is a Hamlib scan_t bit.
type ScanOp uint32

const (
	ScanMem  ScanOp = 0x1
	ScanSlct ScanOp = 0x2
	ScanPrio ScanOp = 0x4
	ScanProg ScanOp = 0x8
	ScanDelt ScanOp = 0x10
	ScanVFO  ScanOp = 0x20
	ScanPLT  ScanOp = 0x40
	ScanStop ScanOp = 0x80
)

var scanNames = []struct {
	op ScanOp
	s  string
}{
	{ScanMem, "MEM"}, {ScanSlct, "SLCT"}, {ScanPrio, "PRIO"}, {ScanProg, "PROG"},
	{ScanDelt, "DELTA"}, {ScanVFO, "VFO"}, {ScanPLT, "PLT"}, {ScanStop, "STOP"},
}

func (op ScanOp) String() string {
	for _, n := range scanNames {
		if n.op == op {
			return n.s
		}
	}
	return ""
}

// ParseScan is Hamlib rig_parse_scan (0 when unknown).
func ParseScan(s string) ScanOp {
	for _, n := range scanNames {
		if n.s == s {
			return n.op
		}
	}
	return 0
}
