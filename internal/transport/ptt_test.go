package transport

import (
	"errors"
	"os"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// fakeFTDI stands in for the FT232R's modem-control outputs: it replaces the
// TIOCM ioctls for the test and records every change. Opening a port asserts
// both lines, as the kernel does.
type fakeFTDI struct {
	mu      sync.Mutex
	lines   int
	history []int // line state after every change
}

func useFakeFTDI(t *testing.T) *fakeFTDI {
	t.Helper()
	f := &fakeFTDI{lines: LineRTS | LineDTR}
	get, bis, bic := tiocmGet, tiocmBis, tiocmBic
	tiocmGet = func(int) (int, error) { f.mu.Lock(); defer f.mu.Unlock(); return f.lines, nil }
	tiocmBis = func(_, b int) error { f.set(f.lines | b); return nil }
	tiocmBic = func(_, b int) error { f.set(f.lines &^ b); return nil }
	t.Cleanup(func() { tiocmGet, tiocmBis, tiocmBic = get, bis, bic })
	return f
}

func (f *fakeFTDI) set(lines int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lines = lines
	f.history = append(f.history, lines)
}

func (f *fakeFTDI) keyed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lines&LineRTS != 0 && f.lines&LineDTR == 0
}

func (f *fakeFTDI) everKeyed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.history {
		if l&LineRTS != 0 && l&LineDTR == 0 {
			return true
		}
	}
	return false
}

func openPTYSerial(t *testing.T, hw bool) *Serial {
	t.Helper()
	p, err := OpenPTY()
	if err != nil {
		t.Skip("no pty available:", err)
	}
	t.Cleanup(func() { p.Close() })
	s := NewSerial(p.SlavePath, 19200, LinkConfig{})
	s.HardwarePTT = hw
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenReleasesLinesAndSetsHUPCL(t *testing.T) {
	f := useFakeFTDI(t)
	s := openPTYSerial(t, true)
	if f.lines != 0 {
		t.Fatalf("lines after open = %#x, want RTS and DTR released", f.lines)
	}
	var tio *unix.Termios
	if err := control(s.f, func(fd int) (err error) { tio, err = unix.IoctlGetTermios(fd, unix.TCGETS2); return }); err != nil {
		t.Fatal(err)
	}
	if tio.Cflag&unix.HUPCL == 0 {
		t.Fatal("HUPCL not set: a crash would leave the lines as they were")
	}
}

func TestOpenIsExclusive(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("TIOCEXCL does not apply to root")
	}
	useFakeFTDI(t)
	s := openPTYSerial(t, false)
	_, err := os.OpenFile(s.Path, os.O_RDWR|unix.O_NOCTTY, 0)
	if !errors.Is(err, unix.EBUSY) {
		t.Fatalf("second open: %v, want EBUSY", err)
	}
}

func TestPTTLineKeysOnlyWhenEnabled(t *testing.T) {
	f := useFakeFTDI(t)
	s := openPTYSerial(t, false)
	if err := s.SetPTTLine(true); !errors.Is(err, ErrPTTLineDisabled) {
		t.Fatalf("SetPTTLine(true) without HardwarePTT: %v", err)
	}
	if f.everKeyed() {
		t.Fatal("lines reached the keying state")
	}
	// Unkeying is always allowed.
	if err := s.SetPTTLine(false); err != nil {
		t.Fatal(err)
	}
}

func TestPTTLineKeyUnkey(t *testing.T) {
	f := useFakeFTDI(t)
	s := openPTYSerial(t, true)
	if err := s.SetPTTLine(true); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.PTTLine(); !on || !f.keyed() {
		t.Fatalf("not keyed: lines %#x", f.lines)
	}
	if err := s.SetPTTLine(false); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.PTTLine(); on || f.lines != 0 {
		t.Fatalf("not unkeyed: lines %#x", f.lines)
	}
}

func TestPTTLineRefusesWithDTRAsserted(t *testing.T) {
	f := useFakeFTDI(t)
	s := openPTYSerial(t, true)
	f.set(LineDTR) // something else asserted DTR
	if err := s.SetPTTLine(true); err == nil {
		t.Fatal("keyed with DTR asserted")
	}
	if f.lines&LineRTS != 0 {
		t.Fatal("RTS asserted anyway")
	}
}

func TestCloseUnkeys(t *testing.T) {
	f := useFakeFTDI(t)
	s := openPTYSerial(t, true)
	if err := s.SetPTTLine(true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if f.lines != 0 {
		t.Fatalf("lines after close = %#x", f.lines)
	}
	if err := s.SetPTTLine(true); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("SetPTTLine on a closed port: %v", err)
	}
}

func TestHardwarePTTNeedsModemControl(t *testing.T) {
	p, err := OpenPTY()
	if err != nil {
		t.Skip("no pty available:", err)
	}
	defer p.Close()
	// A pty has no RTS/DTR: fine for CI-V, but not for hardware PTT.
	s := NewSerial(p.SlavePath, 19200, LinkConfig{})
	s.HardwarePTT = true
	if err := s.Open(); err == nil {
		s.Close()
		t.Fatal("Open succeeded on a device without RTS/DTR")
	}
}

func TestReopenAfterClose(t *testing.T) {
	f := useFakeFTDI(t)
	s := openPTYSerial(t, true)
	if err := s.SetPTTLine(true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// TIOCEXCL must not lock this process out of its own port.
	if err := s.Open(); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if on, _ := s.PTTLine(); on || f.keyed() {
		t.Fatal("reopen started keyed")
	}
}
