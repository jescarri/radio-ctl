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
	Addr byte   // Transceiver CI-V address (re_id).
	Ctrl byte   // Control ID (CTRLID on half-duplex serial).
	Cmd  byte   // Command byte (C_*).
	Sub  *byte  // Optional sub-command byte; nil when absent.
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

// Frame-level constants from Hamlib icom_defs.h.
const (
	BCASTID   = 0x00 // Broadcast address: radio-pushed (transceive) frames.
	COL       = 0xFC // Bus collision marker.
	ACKFrmLen = 6    // Length of an ACK/NAK reply frame: FE FE to from FB|FA FD.
)

// Header is the addressing part of a received CI-V frame.
type Header struct {
	To, From, Cmd byte
}

// SplitFrame validates a complete received frame (FE FE to from cmd … FD) and
// returns its header plus the payload after the command byte (sub-command and
// data, without the trailing FD). ok is false for anything that is not a
// well-formed frame. The returned payload aliases frame.
func SplitFrame(frame []byte) (h Header, payload []byte, ok bool) {
	if len(frame) < ACKFrmLen || frame[0] != PR || frame[1] != PR || frame[len(frame)-1] != FI {
		return Header{}, nil, false
	}
	return Header{To: frame[2], From: frame[3], Cmd: frame[4]}, frame[5 : len(frame)-1], true
}

// IsAsync reports whether a received frame is an unsolicited transceive
// broadcast (addressed to BCASTID), per Hamlib icom_is_async_frame.
func IsAsync(frame []byte) bool {
	return len(frame) >= ACKFrmLen && frame[0] == PR && frame[2] == BCASTID
}
