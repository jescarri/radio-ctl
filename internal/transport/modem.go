package transport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// Modem-status inputs of the CI-V cable's FT232R, used as per-band squelch
// lines (hardware doc §4): DATA (MAIN) pin 6 → NPN buffer → CTS#, DATA (SUB)
// pin 6 → DSR#. Reading them sends nothing on the CI-V bus and never touches
// the RTS/DTR outputs.

// Modem status bits (TIOCM_*).
const (
	LineCTS = unix.TIOCM_CTS
	LineDSR = unix.TIOCM_DSR
	LineDCD = unix.TIOCM_CD
	LineRI  = unix.TIOCM_RI
)

// ModemReader reads and waits on modem-status inputs.
type ModemReader interface {
	// ModemLines returns the TIOCM_* bits currently set.
	ModemLines() (int, error)
	// WaitModemChange blocks until one of the lines in mask changes.
	WaitModemChange(mask int) error
}

// ErrNotOpen is returned when the port is not open.
var ErrNotOpen = errors.New("transport: serial port not open")

func (s *Serial) fd() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return -1, ErrNotOpen
	}
	return int(s.f.Fd()), nil
}

// ModemLines implements ModemReader (TIOCMGET on the open CI-V port).
func (s *Serial) ModemLines() (int, error) {
	fd, err := s.fd()
	if err != nil {
		return 0, err
	}
	return unix.IoctlGetInt(fd, unix.TIOCMGET)
}

// WaitModemChange implements ModemReader (TIOCMIWAIT). ftdi_sio delivers the
// status with every USB bulk-in packet, so this wakes within the FTDI latency
// timer (16 ms default) of a squelch change.
func (s *Serial) WaitModemChange(mask int) error {
	fd, err := s.fd()
	if err != nil {
		return err
	}
	return unix.IoctlSetInt(fd, unix.TIOCMIWAIT, mask)
}

// SquelchLines maps the two squelch inputs to bands.
type SquelchLines struct {
	Main, Sub int // TIOCM_* bit per band (default CTS, DSR)
	// InvertMain and InvertSub flip each band's polarity independently.
	// Default (NPN buffer, hardware doc §4): the line is asserted (pin low)
	// while the radio's squelch is closed. A given FTDI clone may report
	// the opposite sense; the bench run (hardware doc §8) sets these.
	InvertMain, InvertSub bool
	// Poll is the TIOCMGET interval used when TIOCMIWAIT is unsupported
	// (default 10 ms).
	Poll time.Duration
}

func (c SquelchLines) withDefaults() SquelchLines {
	if c.Main == 0 {
		c.Main = LineCTS
	}
	if c.Sub == 0 {
		c.Sub = LineDSR
	}
	if c.Poll <= 0 {
		c.Poll = 10 * time.Millisecond
	}
	return c
}

// Open reports each band's squelch from a TIOCM bit set.
func (c SquelchLines) Open(lines int) (main, sub bool) {
	c = c.withDefaults()
	main = lines&c.Main == 0
	sub = lines&c.Sub == 0
	if c.InvertMain {
		main = !main
	}
	if c.InvertSub {
		sub = !sub
	}
	return
}

// Lines reports the raw TIOCM bits of the squelch inputs (for commissioning
// logs: "CTS set" is easier to check with a meter than "MAIN open").
func (c SquelchLines) Lines(lines int) (cts, dsr bool) {
	c = c.withDefaults()
	return lines&c.Main != 0, lines&c.Sub != 0
}

// WatchSquelch calls fn with the initial squelch state and after every
// change, until ctx is done or the port fails. It blocks in TIOCMIWAIT, and
// falls back to polling TIOCMGET where the driver lacks it. A blocked
// TIOCMIWAIT returns when the port closes; ctx is checked after every wake.
func WatchSquelch(ctx context.Context, mr ModemReader, cfg SquelchLines, fn func(main, sub bool, lines int)) error {
	cfg = cfg.withDefaults()
	mask := cfg.Main | cfg.Sub
	lines, err := mr.ModemLines()
	if err != nil {
		return err
	}
	m, s := cfg.Open(lines)
	fn(m, s, lines)
	poll := false
	for ctx.Err() == nil {
		if !poll {
			if err := mr.WaitModemChange(mask); err != nil {
				if errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EINVAL) {
					poll = true
					continue
				}
				if errors.Is(err, unix.EINTR) {
					continue
				}
				return err
			}
		} else {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(cfg.Poll):
			}
		}
		lines, err := mr.ModemLines()
		if err != nil {
			return err
		}
		if nm, ns := cfg.Open(lines); nm != m || ns != s {
			m, s = nm, ns
			fn(m, s, lines)
		}
	}
	return nil
}

// SetLatencyTimer sets the FTDI USB latency timer of the usb-serial device
// behind path (a /dev/ttyUSBn node or a /dev/serial/by-id symlink) to ms
// milliseconds. The FT232R reports modem-status changes, and CI-V replies,
// within this timer (16 ms default); 1 ms makes the squelch gate snappier
// (hardware doc §4). Writing sysfs usually needs root or a udev rule:
//
//	ACTION=="add", SUBSYSTEM=="usb-serial", DRIVER=="ftdi_sio", ATTR{latency_timer}="1"
func SetLatencyTimer(path string, ms int) error {
	if ms < 1 || ms > 255 {
		return fmt.Errorf("transport: latency timer %d ms out of range (1..255)", ms)
	}
	dev, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	attr := filepath.Join(sysUSBSerial, filepath.Base(dev), "latency_timer")
	if err := os.WriteFile(attr, []byte(strconv.Itoa(ms)+"\n"), 0); err != nil {
		return fmt.Errorf("transport: set FTDI latency timer: %w", err)
	}
	return nil
}

// sysUSBSerial is where usb-serial exposes per-port attributes (a variable
// for tests).
var sysUSBSerial = "/sys/bus/usb-serial/devices"

var _ ModemReader = (*Serial)(nil)
