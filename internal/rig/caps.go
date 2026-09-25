package rig

import (
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// Caps captures the IC-910 capability set from DESIGN.md (Hamlib ic910.c).
// It is a value type: callers receive a copy via (*Rig).Caps().
type Caps struct {
	// Modes supported by the IC-910 (SSB / CW / FM; RTTY present in the
	// protocol but not declared in caps — D5).
	Modes []civ.Mode

	// VFOs: A/B and MAIN/SUB naming pairs.
	VFOSet []VFO

	// ScanOps supported via C_CTL_SCAN.
	ScanOps []ScanOp

	// VFOOps supported via C_SET_VFO (select, exchange).
	VFOOps []VFOOp

	// Funcs supported via C_CTL_FUNC (S_FUNC_* subs).
	Funcs []Func

	// Levels supported via C_CTL_LVL (S_LV_* subs).
	Levels []Level

	// Meters readable via C_RD_SQSM (S_METER_* subs).
	Meters []Meter

	// Memory channels: 1-99 MEM, 100-105 EDGE, 106 CALL.
	MemChannelsMin int // 1
	MemChannelsMax int // 99
	EdgeChannels   [2]int
	CallChannel    int // 106

	// Tuning steps (Hz) supported via C_SET_TS.
	TuningSteps []int

	// Filters: passband widths for the IC-910 (2-width rig).
	Filters []int // PassbandOmit (normal), PD_NARROW_2 (narrow)

	// Serial rates (baud) accepted by the IC-910 CI-V link.
	SerialRates []int // 300, 600, 1200, 2400, 4800, 9600, 19200

	// Link timing (IC-910 caps).
	Timeout time.Duration // 1000 ms per frame.
	Retries int           // 3 retries on NAK/timeout.

	// Default CI-V address (re_id) for the IC-910.
	DefaultAddr byte // 0x60

	// Preamp/attenuator: the IC-910 offers a 20 dB attenuator.
	AttenuatorMax int // 20 dB
	Preamp        bool

	// ModeMapQuirk (D5): firmware FM(0x05)/RTTY(0x04) swap on some units.
	// Default false = normal mode map. When true, EncodeMode/DecodeMode
	// apply the HAVE_WEIRD_IC910_MODES translation in both directions.
	ModeMapQuirk bool
}

// IC910Caps returns the capability set for an IC-910 with the default
// (normal) mode map. Set ModeMapQuirk per unit where the D5 firmware swap
// applies.
func IC910Caps() Caps {
	return Caps{
		Modes: []civ.Mode{civ.ModeLSB, civ.ModeUSB, civ.ModeCW, civ.ModeFM},

		VFOSet: []VFO{VFOA, VFOMB, VFOMain, VFOSub, VFOMem},

		ScanOps: []ScanOp{
			ScanStop, ScanStartMem, ScanProg, ScanResumeOff, ScanResumeOn,
		},

		VFOOps: []VFOOp{VFOSelectA, VFOSelectB, VFOSelectMain, VFOSelectSub, VFOExchange},

		Funcs: []Func{
			FuncPAMP, FuncAGC, FuncNB, FuncAPF, FuncNR, FuncANF, FuncTONE,
			FuncTSQL, FuncCOMP, FuncVOX, FuncBKIN, FuncAFC, FuncDIAL_LK, FuncSATM,
		},

		Levels: []Level{
			LvlAF, LvlRF, LvlSQL, LvlIF, LvlAPF, LvlNR, LvlCWPitch, LvlRFPwr,
			LvlMicGain, LvlKeySpd, LvlNotchF, LvlComp, LvlVOXGain, LvlAntiVox,
			LvlContrast, LvlBright,
		},

		Meters: []Meter{MeterSQL, MeterSML, MeterRFML, MeterSWR, MeterALC, MeterCOMP},

		MemChannelsMin: 1,
		MemChannelsMax: 99,
		EdgeChannels:   [2]int{100, 105},
		CallChannel:    106,

		TuningSteps: []int{1, 5, 10, 50, 100, 500, 1000, 5000, 10000},

		Filters: []int{civ.PassbandOmit, civ.PD_NARROW_2},

		SerialRates: []int{300, 600, 1200, 2400, 4800, 9600, 19200},

		Timeout:     1000 * time.Millisecond,
		Retries:     3,
		DefaultAddr: 0x60,

		AttenuatorMax: 20,
		Preamp:        true,

		ModeMapQuirk: false,
	}
}
