package rig

import "gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"

// Static IC-910 capabilities (Hamlib rigs/icom/ic910.c ic910_caps). The rigctld
// dump_state/dump_caps emitters and the API /caps endpoint are generated from
// these tables.

// Model is the Hamlib model number of the IC-910 (RIG_MODEL_IC910).
const Model = 3044

// FreqRange is one rx/tx range entry. Power is in milliwatts.
type FreqRange struct {
	Start, End uint64
	Modes      uint64 // Hamlib rmode_t mask
	LowMW      int
	HighMW     int
}

// IC910Modes is the declared mode set (SSB|CW|FM = 0x2e).
const IC910Modes = HamModeUSB | HamModeLSB | HamModeCW | HamModeFM

// RxRanges / TxRanges are range list 1 (ITU region 2 / USA), which is what
// rigctld reports.
var (
	RxRanges = []FreqRange{
		{144_000_000, 148_000_000, IC910Modes, 0, 0},
		{430_000_000, 450_000_000, IC910Modes, 0, 0},
		{1_240_000_000, 1_300_000_000, IC910Modes, 0, 0},
	}
	TxRanges = []FreqRange{
		{144_000_000, 148_000_000, IC910Modes, 5000, 100000},
		{430_000_000, 450_000_000, IC910Modes, 5000, 75000},
		{1_240_000_000, 1_300_000_000, IC910Modes, 0, 0},
	}
)

// InRxRange reports whether hz is inside a receive range.
func InRxRange(hz uint64) bool {
	for _, r := range RxRanges {
		if hz >= r.Start && hz <= r.End {
			return true
		}
	}
	return false
}

// TuningStep is a caps tuning_steps entry.
type TuningStep struct {
	Modes uint64
	Hz    int
}

// TuningSteps mirrors ic910_caps.tuning_steps.
var TuningSteps = []TuningStep{
	{HamModeUSB | HamModeLSB | HamModeCW, 1}, {HamModeUSB | HamModeLSB | HamModeCW, 10},
	{HamModeUSB | HamModeLSB | HamModeCW, 50}, {HamModeUSB | HamModeLSB | HamModeCW, 100},
	{HamModeFM, 100}, {HamModeFM, 5000}, {HamModeFM, 6250}, {HamModeFM, 10000},
	{HamModeFM, 12500}, {HamModeFM, 20000}, {HamModeFM, 25000}, {HamModeFM, 100000},
}

// Filter is a caps filters entry (order matters: the first width for a mode is
// its normal passband).
type Filter struct {
	Modes uint64
	Width int
}

// Filters mirrors ic910_caps.filters.
var Filters = []Filter{
	{HamModeUSB | HamModeLSB | HamModeCW, 2300},
	{HamModeCW, 600},
	{HamModeFM, 15000},
	{HamModeFM, 6000},
}

// hamBit returns the Hamlib rmode_t bit of a CI-V mode.
func hamBit(m Mode) uint64 {
	switch m {
	case civ.ModeLSB:
		return HamModeLSB
	case civ.ModeUSB:
		return HamModeUSB
	case civ.ModeCW:
		return HamModeCW
	case civ.ModeRTTY:
		return HamModeRTTY
	case civ.ModeFM:
		return HamModeFM
	}
	return 0
}

// PassbandNormal returns the normal width for m (rig_passband_normal: the
// first filter declared for the mode), 0 when none.
func PassbandNormalFor(m Mode) int {
	b := hamBit(m)
	for _, f := range Filters {
		if f.Modes&b != 0 {
			return f.Width
		}
	}
	return 0
}

// PassbandNarrowFor returns the next narrower declared filter than normal
// (rig_passband_narrow), 0 when there is none.
func PassbandNarrowFor(m Mode) int {
	b := hamBit(m)
	normal := PassbandNormalFor(m)
	for _, f := range Filters {
		if f.Modes&b != 0 && f.Width < normal {
			return f.Width
		}
	}
	return 0
}

// PassbandWideFor returns the next wider declared filter than normal
// (rig_passband_wide); the IC-910 declares none.
func PassbandWideFor(m Mode) int {
	b := hamBit(m)
	normal := PassbandNormalFor(m)
	for _, f := range Filters {
		if f.Modes&b != 0 && f.Width > normal {
			return f.Width
		}
	}
	return 0
}

// widthForFilter converts the IC-910 filter byte to Hz (icom2rig_mode):
// 1 = normal (wide when declared), 2 = narrow unless a wide filter exists.
func widthForFilter(m Mode, filter byte) int {
	switch filter {
	case 1:
		if w := PassbandWideFor(m); w != 0 {
			return w
		}
		return PassbandNormalFor(m)
	case 2:
		if PassbandWideFor(m) != 0 {
			return PassbandNormalFor(m)
		}
		return PassbandNarrowFor(m)
	}
	return PassbandNormalFor(m)
}

// filterForWidth converts a requested width to the IC-910 filter byte:
// 0 means "omit the filter byte" (RIG_PASSBAND_NORMAL, radio default).
//
// Deviation from Hamlib (documented in docs/COMMANDS.md): Hamlib's
// rig2icom_mode maps width == normal to PD_MEDIUM_3 (0x02), which the
// two-filter IC-910 interprets as NARROW, so `M FM 15000` selects the 6 kHz
// filter. radio-ctl sends 0x01 for any width >= the normal passband.
func filterForWidth(m Mode, width int) byte {
	if width == PassbandNormal {
		return 0
	}
	if width < PassbandNormalFor(m) {
		return civ.PD_NARROW_2
	}
	return 1
}

// CTCSSTones is Hamlib common_ctcss_list in tenths of Hz.
var CTCSSTones = []int{
	670, 693, 719, 744, 770, 797, 825, 854, 885, 915,
	948, 974, 1000, 1035, 1072, 1109, 1148, 1188, 1230, 1273,
	1318, 1365, 1413, 1462, 1514, 1567, 1598, 1622, 1655, 1679,
	1713, 1738, 1773, 1799, 1835, 1862, 1899, 1928, 1966, 1995,
	2035, 2065, 2107, 2181, 2257, 2291, 2336, 2418, 2503, 2541,
}

func validTone(tenths int) bool {
	for _, t := range CTCSSTones {
		if t == tenths {
			return true
		}
	}
	return false
}

// Memory channel layout (ic910_caps.chan_list).
const (
	MemFirst  = 1
	MemLast   = 99
	EdgeFirst = 100
	EdgeLast  = 105
	CallChan  = 106
)

// Preamp and attenuator lists (dB).
var (
	PreampList = []int{20}
	AttList    = []int{20}
)

// STRENGTH calibration: UNKNOWN_IC_STR_CAL = {{0,-60},{255,60}}.
func rawToStrength(raw int) int {
	v := -60.0 + float64(raw)*120.0/255.0
	if v < 0 {
		return int(v - 0.5)
	}
	return int(v + 0.5)
}
