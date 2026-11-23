package transport

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// Hardware PTT through the RTS ∧ ¬DTR gate (hardware doc
// ic910-ptt-correction.md §4). The FT232R's RTS# and DTR# outputs are active
// low: asserting a TIOCM bit puts its pad at 0 V. The gate grounds DATA MAIN
// pin 3 only while RTS is asserted AND DTR is released, a state no port open,
// close, crash or unplug produces:
//
//	port open (kernel asserts both)  RTS 0 V, DTR 0 V  -> not keyed
//	after openLocked releases both   RTS 5 V, DTR 5 V  -> not keyed
//	SetPTTLine(true)                 RTS 0 V, DTR 5 V  -> KEYED
//	close / crash (HUPCL), unplug    lines released / gate unpowered
//
// Each change is a single TIOCMBIS/TIOCMBIC, which ftdi_sio sends as one
// SET_MODEM_CTRL request, so the lines never pass through a keying state on
// the way.

// Modem-control outputs (TIOCM_*).
const (
	LineRTS = unix.TIOCM_RTS
	LineDTR = unix.TIOCM_DTR
)

// ErrPTTLineDisabled is returned when keying is asked of a port that was not
// opened for hardware PTT (the transport's own transmit interlock).
var ErrPTTLineDisabled = errors.New("transport: hardware PTT is not enabled on this port")

// Modem-control ioctls, variables so tests can stand in for an FTDI.
var (
	tiocmGet = func(fd int) (int, error) { return unix.IoctlGetInt(fd, unix.TIOCMGET) }
	tiocmBis = func(fd, bits int) error { return unix.IoctlSetPointerInt(fd, unix.TIOCMBIS, bits) }
	tiocmBic = func(fd, bits int) error { return unix.IoctlSetPointerInt(fd, unix.TIOCMBIC, bits) }
)

// noModemControl reports whether err means the device has no RTS/DTR (a pty).
func noModemControl(err error) bool {
	return errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EINVAL)
}

// releaseLines drops RTS and DTR (gate idle) right after an open. A device
// without modem control is fine unless hardware PTT depends on it.
func (s *Serial) releaseLines(fd int) error {
	err := tiocmBic(fd, LineRTS|LineDTR)
	if err == nil || (!s.HardwarePTT && noModemControl(err)) {
		return nil
	}
	return fmt.Errorf("transport: release RTS/DTR: %w", err)
}

// SetPTTLine keys (RTS asserted, DTR released) or unkeys (RTS released) the
// hardware PTT gate. It never opens the port: after an unplug it fails until
// the next transaction reopens it, and a reopen always starts unkeyed.
func (s *Serial) SetPTTLine(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return ErrNotOpen
	}
	if !on {
		return control(s.f, func(fd int) error { return tiocmBic(fd, LineRTS) })
	}
	if !s.HardwarePTT {
		return ErrPTTLineDisabled
	}
	return control(s.f, func(fd int) error {
		lines, err := tiocmGet(fd)
		if err != nil {
			return err
		}
		if lines&LineDTR != 0 {
			// RTS with DTR asserted would not key; something else changed
			// the lines. Refuse rather than fix it up while about to transmit.
			return errors.New("transport: DTR is asserted; refusing to key the PTT gate")
		}
		return tiocmBis(fd, LineRTS)
	})
}

// PTTLine reports whether the gate's inputs are in the keying state.
func (s *Serial) PTTLine() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return false, ErrNotOpen
	}
	var lines int
	err := control(s.f, func(fd int) (err error) { lines, err = tiocmGet(fd); return })
	if err != nil {
		return false, err
	}
	return lines&LineRTS != 0 && lines&LineDTR == 0, nil
}
