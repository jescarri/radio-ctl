package civ

// Mode is a CI-V operating-mode byte (rig2icom_mode / ic910_r2i_mode).
type Mode byte

// Operating modes used by the IC-910. Values are the on-wire CI-V bytes.
const (
	ModeLSB  Mode = 0x00
	ModeUSB  Mode = 0x01
	ModeCW   Mode = 0x03
	ModeRTTY Mode = 0x04 // Present in the protocol; not declared in IC-910 caps (D5).
	ModeFM   Mode = 0x05
)

// String returns the human-readable mode name.
func (m Mode) String() string {
	switch m {
	case ModeLSB:
		return "LSB"
	case ModeUSB:
		return "USB"
	case ModeCW:
		return "CW"
	case ModeRTTY:
		return "RTTY"
	case ModeFM:
		return "FM"
	default:
		return "UNKNOWN"
	}
}

// Passband width bytes. The IC-910 is a 2-width rig: normal = omit passband,
// narrow = PD_NARROW_2.
const (
	PassbandOmit   = -1 // Normal width: do not send a passband byte.
	PD_NARROW_2    = 0x02
)

// Firmware quirk (D5): some IC-910 units swap the FM(0x05)/RTTY(0x04) codes.
// Hamlib HAVE_WEIRD_IC910_MODES maps FM->RTTY on set and RTTY->FM on get.
// EncodeMode/DecodeMode implement this when quirk is true; identity otherwise.

// EncodeMode maps a logical mode to the wire byte for a unit with the given
// firmware quirk flag (default off = normal map).
func EncodeMode(m Mode, quirk bool) byte {
	if quirk {
		switch m {
		case ModeFM:
			return byte(ModeRTTY)
		case ModeRTTY:
			return byte(ModeFM)
		}
	}
	return byte(m)
}

// DecodeMode maps a wire byte back to a logical mode for a unit with the given
// firmware quirk flag (default off = normal map). Unknown bytes decode as-is.
func DecodeMode(b byte, quirk bool) Mode {
	if quirk {
		switch b {
		case byte(ModeRTTY):
			return ModeFM
		case byte(ModeFM):
			return ModeRTTY
		}
	}
	return Mode(b)
}
