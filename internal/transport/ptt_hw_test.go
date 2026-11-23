//go:build hardware

package transport

// Bench test of the hardware PTT path on the real FTDI cable, RADIO
// DISCONNECTED (docs/hardware/rework-acceptance/README.md, Suite 1 wiring:
// +5 V through 10 kΩ on DATA MAIN pin 3, scope on RTS/DTR/Q4 base/PTTP).
// It never sends a CI-V frame. Run only on the bench:
//
//	RADIOCTL_HW_PTT_DEVICE=/dev/ttyUSB0 go test -tags hardware -run HardwarePTT -v ./internal/transport
//
// Each step parks the lines and waits RADIOCTL_HW_PTT_HOLD (default 3 s), or,
// with RADIOCTL_HW_PTT_SYNC=<dir>, writes <dir>/step-<n>-<name> and waits for
// <dir>/ack-<n> so a measurement script can read the scope at every step.

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func hwDevice(t *testing.T) string {
	dev := os.Getenv("RADIOCTL_HW_PTT_DEVICE")
	if dev == "" {
		t.Skip("set RADIOCTL_HW_PTT_DEVICE (bench only, radio disconnected)")
	}
	return dev
}

func hwStep(t *testing.T, n int, name string) {
	t.Helper()
	t.Logf("step %d: %s", n, name)
	dir := os.Getenv("RADIOCTL_HW_PTT_SYNC")
	if dir == "" {
		hold := 3 * time.Second
		if d, err := time.ParseDuration(os.Getenv("RADIOCTL_HW_PTT_HOLD")); err == nil {
			hold = d
		}
		time.Sleep(hold)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("step-%d-%s", n, name)), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ack := filepath.Join(dir, fmt.Sprintf("ack-%d", n))
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(ack); err == nil {
			return
		}
	}
	t.Fatalf("no %s", ack)
}

func hwLines(t *testing.T, s *Serial, wantKeyed bool) {
	t.Helper()
	on, err := s.PTTLine()
	if err != nil {
		t.Fatal(err)
	}
	if on != wantKeyed {
		t.Fatalf("PTTLine() = %v, want %v", on, wantKeyed)
	}
}

func TestHardwarePTTSequence(t *testing.T) {
	dev := hwDevice(t)

	// A port opened without HardwarePTT can never key.
	s := NewSerial(dev, DefaultBaud, LinkConfig{})
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, false)
	hwStep(t, 1, "open-cat-idle")
	if err := s.SetPTTLine(true); err != ErrPTTLineDisabled {
		t.Fatalf("SetPTTLine(true) without HardwarePTT: %v", err)
	}
	hwLines(t, s, false)
	hwStep(t, 2, "cat-key-refused")
	s.Close()

	s = NewSerial(dev, DefaultBaud, LinkConfig{})
	s.HardwarePTT = true
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, false)
	hwStep(t, 3, "open-hw-idle")
	if err := s.SetPTTLine(true); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, true)
	hwStep(t, 4, "keyed")
	if err := s.SetPTTLine(false); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, false)
	hwStep(t, 5, "unkeyed")
	if err := s.SetPTTLine(true); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, true)
	hwStep(t, 6, "keyed-again")
	s.Close()
	hwStep(t, 7, "closed-while-keyed")

	// A reopen always starts unkeyed.
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, false)
	hwStep(t, 8, "reopened-idle")
	s.Close()
}

// TestHardwarePTTOpenClose opens and closes the port repeatedly without
// keying. Arm the scope on a C4 falling edge first: it must never trigger,
// since an open passes only through "both asserted" and "both released".
func TestHardwarePTTOpenClose(t *testing.T) {
	dev := hwDevice(t)
	for i := 0; i < 20; i++ {
		s := NewSerial(dev, DefaultBaud, LinkConfig{})
		s.HardwarePTT = true
		if err := s.Open(); err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		hwLines(t, s, false)
		time.Sleep(50 * time.Millisecond)
		s.Close()
		time.Sleep(50 * time.Millisecond)
	}
}

// TestHardwarePTTCrash keys and SIGKILLs itself: HUPCL must release the lines.
// The test binary dies, so `go test` reports it as failed; the scope is the
// verdict.
func TestHardwarePTTCrash(t *testing.T) {
	dev := hwDevice(t)
	if os.Getenv("RADIOCTL_HW_PTT_CRASH") == "" {
		t.Skip("set RADIOCTL_HW_PTT_CRASH=1 to SIGKILL the test binary while keyed")
	}
	s := NewSerial(dev, DefaultBaud, LinkConfig{})
	s.HardwarePTT = true
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPTTLine(true); err != nil {
		t.Fatal(err)
	}
	hwLines(t, s, true)
	hwStep(t, 1, "crash-keyed")
	syscall.Kill(os.Getpid(), syscall.SIGKILL)
}
