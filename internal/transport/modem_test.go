package transport

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakeModem simulates the FT232R status inputs.
type fakeModem struct {
	mu     sync.Mutex
	lines  int
	change chan struct{}
	noWait bool
}

func (f *fakeModem) ModemLines() (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lines, nil
}

func (f *fakeModem) WaitModemChange(int) error {
	if f.noWait {
		return unix.ENOTTY
	}
	<-f.change
	return nil
}

func (f *fakeModem) set(lines int) {
	f.mu.Lock()
	f.lines = lines
	f.mu.Unlock()
	if !f.noWait {
		f.change <- struct{}{}
	}
}

func TestSquelchLinesPolarity(t *testing.T) {
	var c SquelchLines
	// NPN buffer: line asserted (TIOCM bit set) = radio squelch closed.
	if m, s := c.Open(LineCTS | LineDSR); m || s {
		t.Fatal("asserted lines read as open")
	}
	if m, s := c.Open(LineCTS); m || !s {
		t.Fatal("MAIN must follow CTS, SUB DSR")
	}
	// An unwired FTDI input floats high (deasserted) and reads as open.
	if m, s := c.Open(0); !m || !s {
		t.Fatal("deasserted lines read as closed")
	}
	c.InvertMain = true
	if m, s := c.Open(0); m || !s {
		t.Fatal("InvertMain must flip MAIN only")
	}
	c.InvertMain, c.InvertSub = false, true
	if m, s := c.Open(0); !m || s {
		t.Fatal("InvertSub must flip SUB only")
	}
	if cts, dsr := c.Lines(LineCTS); !cts || dsr {
		t.Fatal("raw line report")
	}
}

func TestWatchSquelch(t *testing.T) {
	for _, poll := range []bool{false, true} {
		fm := &fakeModem{lines: LineCTS | LineDSR, change: make(chan struct{}), noWait: poll}
		type st struct{ m, s bool }
		got := make(chan st, 10)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- WatchSquelch(ctx, fm, SquelchLines{Poll: time.Millisecond}, func(m, s bool, _ int) { got <- st{m, s} })
		}()
		expect := func(want st) {
			t.Helper()
			select {
			case g := <-got:
				if g != want {
					t.Fatalf("poll=%v: got %+v want %+v", poll, g, want)
				}
			case <-time.After(time.Second):
				t.Fatalf("poll=%v: no callback for %+v", poll, want)
			}
		}
		expect(st{false, false})
		fm.set(LineDSR) // MAIN opens
		expect(st{true, false})
		fm.set(0) // SUB opens
		expect(st{true, true})
		cancel()
		if !poll {
			fm.change <- struct{}{} // wake the blocked wait
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestSetLatencyTimer(t *testing.T) {
	dir := t.TempDir()
	old := sysUSBSerial
	sysUSBSerial = filepath.Join(dir, "sys")
	defer func() { sysUSBSerial = old }()
	if err := os.MkdirAll(filepath.Join(sysUSBSerial, "ttyUSB0"), 0o755); err != nil {
		t.Fatal(err)
	}
	attr := filepath.Join(sysUSBSerial, "ttyUSB0", "latency_timer")
	if err := os.WriteFile(attr, []byte("16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A /dev/serial/by-id style symlink resolves to the ttyUSB node.
	dev := filepath.Join(dir, "ttyUSB0")
	if err := os.WriteFile(dev, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "usb-FTDI_FT232R_USB_UART-if00-port0")
	if err := os.Symlink(dev, link); err != nil {
		t.Fatal(err)
	}
	if err := SetLatencyTimer(link, 1); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(attr); string(b) != "1\n" {
		t.Fatalf("latency_timer = %q", b)
	}
	if SetLatencyTimer(link, 0) == nil || SetLatencyTimer(link, 256) == nil {
		t.Fatal("out-of-range latency accepted")
	}
}
