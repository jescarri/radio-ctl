package civ

// Read-only frame classification.
//
// IsReadOnlyFrame reports whether a host→rig CI-V frame can only READ rig state
// (it never changes a setting, never transmits, never keys PTT). It is the
// allow-list used by the read-only safety guard (transport ReadOnly mode and the
// civ-guard pty proxy) so that live validation against a real radio can never
// alter it.
//
// The rule is shape-based and deliberately conservative: a command is a read
// only when it is sent with no data payload AND belongs to a command family
// whose payload-less form is a query on the IC-910 (per Hamlib icom.c and the
// IC-910H manual, Chapter 13). Anything unknown is treated as a write.
//
//	0x03 / 0x04 / 0x0C            read freq / mode / duplex offset (no sub)
//	0x0F / 0x10 / 0x11 / 0x12     read split / tuning step / att / antenna (no sub)
//	0x14 xx / 0x15 xx / 0x16 xx   read level / meter / function (sub, no data)
//	0x1B xx / 0x21 xx             read tone / RIT (sub, no data)
//	0x19 00                       read transceiver ID
//	0x1A 02/03/04/06/07/08        read IC-910H parameters (sub, no data)
//	0x1C 00                       read PTT state (NEVER with a data byte)
//
// Everything else — 0x05 set freq, 0x06 set mode, 0x07 select VFO, 0x08 select
// memory, 0x09/0x0A/0x0B memory ops, 0x0E scan, 0x17 CW, 0x18 power, any frame
// with a data payload — is rejected.
func IsReadOnlyFrame(frame []byte) bool {
	// FE FE addr ctrl cmd [sub] FD — reads are 6 or 7 bytes long.
	if len(frame) < 6 || len(frame) > 7 {
		return false
	}
	if frame[0] != PR || frame[1] != PR || frame[len(frame)-1] != FI {
		return false
	}
	cmd := frame[4]
	hasSub := len(frame) == 7
	var sub byte
	if hasSub {
		sub = frame[5]
	}
	switch cmd {
	case C_RD_FREQ, C_RD_MODE, C_R_O_DUP_OFFS:
		return !hasSub
	case C_CTL_SPL, C_SET_TS, C_CTL_ATT, C_CTL_ANT:
		return !hasSub
	case C_CTL_LVL, C_RD_SQSM, C_CTL_FUNC, C_SET_TONE, C_CTL_RIT:
		return hasSub
	case C_RD_TRXID:
		return hasSub && sub == 0x00
	case C_CTL_MEM:
		if !hasSub {
			return false
		}
		switch sub {
		case S_MEM_VOXGAIN, S_MEM_VOXDELAY, S_MEM_ANTIVOX, S_MEM_RIT,
			S_MEM_SATMODE910, S_MEM_BANDSCOPE:
			return true
		}
		return false
	case C_CTL_PTT:
		// Only the payload-less query form. A data byte would key/unkey.
		return hasSub && sub == S_PTT
	}
	return false
}

// IsPTTWrite reports whether a host→rig frame would change the PTT state
// (C_CTL_PTT with a data byte). Used as a hard, independent PTT interlock.
func IsPTTWrite(frame []byte) bool {
	return len(frame) >= 8 && frame[0] == PR && frame[1] == PR &&
		frame[4] == C_CTL_PTT && frame[5] == S_PTT && frame[len(frame)-1] == FI
}

// IsTransmitFrame reports whether a host→rig frame can cause the rig to
// transmit: a PTT write or a CW send (C_SEND_CW keys the transmitter when
// break-in is enabled).
func IsTransmitFrame(frame []byte) bool {
	if IsPTTWrite(frame) {
		return true
	}
	return len(frame) >= 6 && frame[0] == PR && frame[1] == PR && frame[4] == C_SEND_CW
}
