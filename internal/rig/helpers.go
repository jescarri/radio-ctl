package rig

import (
	"errors"
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// ErrNotImplemented is returned by a Command method the IC-910 (or this build)
// does not support. Callers map it to Hamlib ENIMPL (-4).
var ErrNotImplemented = errors.New("rig: operation not implemented for IC-910")

// rigErr wraps a failed Transceive into a descriptive error. A NAK (ack=false)
// or transport error both surface here.
func rigErr(op string, ack bool, err error) error {
	if err != nil {
		return fmt.Errorf("rig: %s: %w", op, err)
	}
	return fmt.Errorf("rig: %s: NAK from radio", op)
}

// encodeLevel encodes a level/tone value as the single data byte the IC-910
// expects for C_CTL_LVL / C_SET_TONE / C_CTL_FUNC.
func encodeLevel(v int) ([]byte, error) {
	if v < 0 || v > 255 {
		return nil, fmt.Errorf("rig: value %d out of 0-255 range", v)
	}
	return []byte{byte(v)}, nil
}

// encodeSignedHz encodes a signed Hz offset (RIT/XIT/duplex) as 5 BCD bytes of
// the magnitude, matching Hamlib's to_bcd(abs(value), 10). Sign is carried by
// the surrounding command context; the IC-910 reports magnitude.
func encodeSignedHz(hz int) ([]byte, error) {
	if hz < 0 {
		hz = -hz
	}
	return civ.ToBCD(uint64(hz), civ.FreqDigitsIC910)
}

// name returns a stable short identifier for bus events.
func (f Func) name() string {
	switch f {
	case FuncPAMP:
		return "pamp"
	case FuncAGC:
		return "agc"
	case FuncNB:
		return "nb"
	case FuncAPF:
		return "apf"
	case FuncNR:
		return "nr"
	case FuncANF:
		return "anf"
	case FuncTONE:
		return "tone"
	case FuncTSQL:
		return "tsql"
	case FuncCOMP:
		return "comp"
	case FuncVOX:
		return "vox"
	case FuncBKIN:
		return "bkin"
	case FuncAFC:
		return "afc"
	case FuncDIAL_LK:
		return "dial_lk"
	case FuncSATM:
		return "satm"
	default:
		return fmt.Sprintf("func%d", int(f))
	}
}

// name returns a stable short identifier for bus events.
func (l Level) name() string {
	switch l {
	case LvlAF:
		return "af"
	case LvlRF:
		return "rf"
	case LvlSQL:
		return "sql"
	case LvlIF:
		return "if"
	case LvlAPF:
		return "apf"
	case LvlNR:
		return "nr"
	case LvlCWPitch:
		return "cwpitch"
	case LvlRFPwr:
		return "rfpwr"
	case LvlMicGain:
		return "micgain"
	case LvlKeySpd:
		return "keyspd"
	case LvlNotchF:
		return "notchf"
	case LvlComp:
		return "comp"
	case LvlVOXGain:
		return "voxgain"
	case LvlAntiVox:
		return "antivox"
	case LvlContrast:
		return "contrast"
	case LvlBright:
		return "bright"
	default:
		return fmt.Sprintf("level%d", int(l))
	}
}

// name returns a stable short identifier for bus events.
func (m Meter) name() string {
	switch m {
	case MeterSQL:
		return "sql"
	case MeterSML:
		return "sml"
	case MeterRFML:
		return "rfml"
	case MeterSWR:
		return "swr"
	case MeterALC:
		return "alc"
	case MeterCOMP:
		return "comp"
	default:
		return fmt.Sprintf("meter%d", int(m))
	}
}

// abs returns the absolute value of an int.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
