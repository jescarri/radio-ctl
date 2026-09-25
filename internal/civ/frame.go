// Package civ is the pure CI-V protocol layer for ICOM radios: frame codec,
// BCD frequency encoding, mode/passband maps and command constants.
// It performs no I/O and has no external dependencies.
package civ

import "errors"

// Frame primitives (ICOM half-duplex serial CI-V).
const (
	PR = 0xFE // Preamble byte, sent twice at the start of every frame.
	FI = 0xFD // End-of-message byte, terminates every frame.
)

// CTRLID is the control ID for half-duplex serial links (Hamlib CTRLID).
const CTRLID = 0xE0

// ACK and NAK are the single-byte replies a rig sends to a command.
const (
	ACK = 0xFB // Acknowledge: command accepted.
	NAK = 0xFA // Negative acknowledge: command rejected.
)

// SNone means "no sub-command byte" when building frames.
const SNone = -1

// ErrBCDRange is returned when a frequency does not fit the requested BCD digit count.
var ErrBCDRange = errors.New("civ: frequency out of range for requested BCD digits")

// Frame describes one CI-V command before encoding.
type Frame struct {
	Addr byte  // Transceiver CI-V address (re_id).
	Ctrl byte  // Control ID (CTRLID on half-duplex serial).
	Cmd  byte  // Command byte (C_*).
	Sub  *byte // Optional sub-command byte; nil when absent.
	Data []byte // Optional data payload after the sub-command.
}

// BuildFrame encodes a CI-V frame: FE FE addr ctrl cmd [sub] data FD.
// Pass SNone (-1) for sub to omit the sub-command byte.
func BuildFrame(addr, ctrl, cmd byte, sub int, data []byte) []byte {
	out := make([]byte, 0, 6+len(data))
	out = append(out, PR, PR, addr, ctrl, cmd)
	if sub != SNone {
		out = append(out, byte(sub))
	}
	out = append(out, data...)
	return append(out, FI)
}

// Note: there is no generic "parse a raw frame" helper in this package.
// ICOM's half-duplex serial protocol is sequential (command frame, then ACK/NAK
// byte, then optional data terminated by FI), and the sub-command vs data split
// depends on the command — so response parsing lives in internal/transport,
// where the expected shape is known.
