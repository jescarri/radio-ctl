package rig

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// fakeKeyer is a hardware PTT line wired to the emulator: keying it makes the
// FakeRig report PTT on, as the IC-910 does when DATA MAIN pin 3 is grounded.
// deaf leaves the radio unaware of the line (a broken wire); fail makes the
// line itself fail.
type fakeKeyer struct {
	f    *transport.FakeRig
	mu   sync.Mutex
	on   bool
	keys int
	deaf bool
	fail bool
}

func (k *fakeKeyer) SetPTTLine(on bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fail && on {
		return errors.New("line failed")
	}
	k.on = on
	if on {
		k.keys++
	}
	if !k.deaf {
		k.f.Snapshot(func(f *transport.FakeRig) { f.PTT = on })
	}
	return nil
}

func (k *fakeKeyer) state() (on bool, keys int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.on, k.keys
}

func newKeyerEnv(t *testing.T, allowTX bool) (*env, *fakeKeyer) {
	t.Helper()
	k := &fakeKeyer{}
	guard := transport.Guard(nil)
	if !allowTX {
		guard = transport.NoTransmitGuard
	}
	e := newEnv(t, Config{AllowTransmit: allowTX, PTTKeyer: k, PTTConfirm: 50 * time.Millisecond}, guard)
	k.f = e.f
	return e, k
}

func noPTTWrites(t *testing.T, e *env) {
	t.Helper()
	for _, fr := range e.sent() {
		if strings.HasPrefix(fr, "fe fe 60 e0 1c 00 0") {
			t.Fatalf("CI-V PTT write with a hardware keyer: %s", fr)
		}
	}
}

func TestHardwarePTTKeysThroughLine(t *testing.T) {
	e, k := newKeyerEnv(t, true)
	e.do(t, func(s *Session) error { return s.SetPTT(true) })
	if on, _ := k.state(); !on || !e.r.PTTCached() {
		t.Fatal("not keyed")
	}
	e.do(t, func(s *Session) error { return s.SetPTT(false) })
	if on, _ := k.state(); on || e.r.PTTCached() {
		t.Fatal("not unkeyed")
	}
	noPTTWrites(t, e)
}

func TestHardwarePTTRefusedWithoutTransmit(t *testing.T) {
	e, k := newKeyerEnv(t, false)
	if code := CodeOf(e.r.Do(func(s *Session) error { return s.SetPTT(true) })); code != ERJCTED {
		t.Fatalf("code %s, want ERJCTED", code)
	}
	if _, keys := k.state(); keys != 0 {
		t.Fatal("line keyed with transmit disabled")
	}
}

func TestHardwarePTTUnconfirmedKeyIsDropped(t *testing.T) {
	e, k := newKeyerEnv(t, true)
	k.deaf = true // the radio never sees the line
	err := e.r.Do(func(s *Session) error { return s.SetPTT(true) })
	if err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("err = %v", err)
	}
	if on, keys := k.state(); on || keys != 1 {
		t.Fatalf("line on=%v keys=%d, want dropped after one attempt", on, keys)
	}
	if e.r.PTTCached() {
		t.Fatal("cached PTT left on")
	}
	noPTTWrites(t, e)
}

func TestHardwarePTTLineFailure(t *testing.T) {
	e, k := newKeyerEnv(t, true)
	k.fail = true
	if code := CodeOf(e.r.Do(func(s *Session) error { return s.SetPTT(true) })); code != EIO {
		t.Fatalf("code %s, want EIO", code)
	}
	if on, _ := k.state(); on {
		t.Fatal("line left keyed")
	}
}

func TestHardwarePTTUnkeyNotConfirmed(t *testing.T) {
	e, k := newKeyerEnv(t, true)
	e.do(t, func(s *Session) error { return s.SetPTT(true) })
	k.deaf = true // the radio stays in TX after the line drops
	if err := e.r.Do(func(s *Session) error { return s.SetPTT(false) }); err == nil {
		t.Fatal("unkey reported success while the radio still transmits")
	}
	if on, _ := k.state(); on {
		t.Fatal("line still keyed")
	}
}
