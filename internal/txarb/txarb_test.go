package txarb

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// All tests run against FakeRig. Nothing here may ever be pointed at a real
// radio.

type env struct {
	a    *Arbiter
	r    *rig.Rig
	f    *transport.FakeRig
	sink *audio.NullSink
	p    *audio.Player

	mu     sync.Mutex
	events []rig.Event
}

type opts struct {
	allowTX  bool
	callsign string
	cfg      Config
}

func newEnv(t *testing.T, o opts) *env {
	t.Helper()
	f := transport.NewFakeRig()
	guard := transport.Guard(nil)
	if !o.allowTX {
		guard = transport.NoTransmitGuard
	}
	link := transport.NewFakeLink(f, transport.LinkConfig{Guard: guard, Timeout: 200 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link, AllowTransmit: o.allowTX})
	if err != nil {
		t.Fatal(err)
	}
	sink := &audio.NullSink{Keep: true}
	p := audio.NewPlayer(func() (audio.Sink, error) { return sink, nil }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go p.Run(ctx)
	for deadline := time.Now().Add(2 * time.Second); !p.Status().Running; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("player never started")
		}
	}
	cfg := o.cfg
	cfg.Rig, cfg.Player = r, p
	cs := o.callsign
	cfg.Callsign = func() string { return cs }
	e := &env{r: r, f: f, sink: sink, p: p}
	r.Bus().Subscribe(func(ev rig.Event) {
		e.mu.Lock()
		e.events = append(e.events, ev)
		e.mu.Unlock()
	})
	e.a = New(cfg)
	t.Cleanup(func() {
		e.a.Close()
		cancel()
		r.Close()
	})
	return e
}

func (e *env) radioPTT() bool {
	var on bool
	e.f.Snapshot(func(f *transport.FakeRig) { on = f.PTT })
	return on
}

func (e *env) waitEvent(match func(rig.Event) bool) bool {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		for _, ev := range e.events {
			if match(ev) {
				e.mu.Unlock()
				return true
			}
		}
		e.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func ready(t *testing.T) *env {
	e := newEnv(t, opts{allowTX: true, callsign: "XE1ABC", cfg: Config{Heartbeat: 150 * time.Millisecond, DataDrain: time.Second}})
	e.a.SetEnabled(true)
	return e
}

type constSource struct {
	name string
	val  int16
	left int // samples still queued
	mu   sync.Mutex
}

func (c *constSource) ReadTX(p []int16) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.left == 0 {
		return false
	}
	n := min(len(p), c.left)
	for i := range p[:n] {
		p[i] = c.val
	}
	clear(p[n:])
	c.left -= n
	return true
}
func (c *constSource) Pending() int { c.mu.Lock(); defer c.mu.Unlock(); return c.left }
func (c *constSource) Name() string { return c.name }

func TestDenials(t *testing.T) {
	cases := []struct {
		name string
		o    opts
		on   bool
		tnc  bool
		kind Kind
		want string
	}{
		{"no --allow-transmit", opts{callsign: "XE1ABC"}, true, true, Voice, "--allow-transmit"},
		{"operator switch off", opts{allowTX: true, callsign: "XE1ABC"}, false, true, Voice, "switched off"},
		{"no callsign", opts{allowTX: true}, true, true, Voice, "callsign"},
		{"tnc mode off", opts{allowTX: true, callsign: "XE1ABC"}, true, false, TNC, "TNC mode is off"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, c.o)
			e.a.SetEnabled(c.on)
			e.a.SetTNCEnabled(c.tnc)
			err := e.a.Key("voice:1", c.kind, &constSource{name: "v"})
			var d *DeniedError
			if !errors.As(err, &d) {
				t.Fatalf("Key = %v, want DeniedError", err)
			}
			if !contains(d.Reason, c.want) {
				t.Fatalf("reason %q, want %q", d.Reason, c.want)
			}
			if rig.CodeOf(RigError(err)) != rig.ENAVAIL {
				t.Fatalf("rigctld code = %v, want ENAVAIL (RPRT -11)", rig.CodeOf(RigError(err)))
			}
			if e.radioPTT() {
				t.Fatal("radio keyed after a denial")
			}
			if e.p.Source() != nil {
				t.Fatal("audio gate opened after a denial")
			}
		})
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0))
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestVoiceKeyUnkey(t *testing.T) {
	e := ready(t)
	src := &constSource{name: "voice:1", val: 1000, left: 1 << 30}
	if err := e.a.Key("voice:1", Voice, src); err != nil {
		t.Fatal(err)
	}
	if !e.radioPTT() {
		t.Fatal("radio not keyed")
	}
	if e.p.Source() != src {
		t.Fatal("gate not open to the voice source")
	}
	if st := e.a.Status(); st.Lease == nil || st.Lease.Owner != "voice:1" {
		t.Fatalf("status lease = %+v", st.Lease)
	}
	if err := e.a.Unkey("voice:1"); err != nil {
		t.Fatal(err)
	}
	if e.radioPTT() {
		t.Fatal("radio still keyed")
	}
	if e.p.Source() != nil {
		t.Fatal("gate still open")
	}
	// Unkeying again, or by a non-owner, is a no-op.
	if err := e.a.Unkey("voice:1"); err != nil {
		t.Fatal(err)
	}
}

func TestDeadman(t *testing.T) {
	e := ready(t) // heartbeat 150 ms
	if err := e.a.Key("voice:1", Voice, &constSource{name: "v", left: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	// Heartbeats keep it up past several dead-man periods.
	for range 6 {
		time.Sleep(60 * time.Millisecond)
		if !e.a.Heartbeat("voice:1") {
			t.Fatal("heartbeat refused while keyed")
		}
	}
	if !e.radioPTT() {
		t.Fatal("released despite heartbeats")
	}
	// Then silence: released within the dead-man time (+ margin).
	deadline := time.Now().Add(600 * time.Millisecond)
	for e.radioPTT() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.radioPTT() {
		t.Fatal("dead-man did not unkey")
	}
	if e.a.Heartbeat("voice:1") {
		t.Fatal("heartbeat accepted after release")
	}
}

func TestTimeOutTimer(t *testing.T) {
	e := newEnv(t, opts{allowTX: true, callsign: "XE1ABC", cfg: Config{DataTOT: 150 * time.Millisecond}})
	e.a.SetEnabled(true)
	e.a.SetTNCEnabled(true)
	if err := e.a.Key(OwnerTNC, TNC, &constSource{name: "tnc", left: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for e.radioPTT() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.radioPTT() {
		t.Fatal("TOT did not unkey")
	}
	if !e.waitEvent(func(ev rig.Event) bool { return ev.Kind == rig.EventTX && ev.Text == "time-out timer" }) {
		t.Fatal("no time-out event")
	}
}

func TestOneLeaseAtATime(t *testing.T) {
	e := ready(t)
	e.a.SetTNCEnabled(true)
	if err := e.a.Key("voice:1", Voice, &constSource{name: "v", left: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	// The TNC (rigctld T 1) is refused with RPRT -11 while voice holds it.
	err := e.r.DoHamlib(func(s *rig.Session) error { return RigError(e.a.KeyIn(s, OwnerTNC, TNC, &constSource{name: "tnc"})) })
	if rig.CodeOf(err) != rig.ENAVAIL {
		t.Fatalf("TNC during voice: %v", err)
	}
	if err := e.a.Key("voice:2", Voice, &constSource{name: "v2"}); err == nil {
		t.Fatal("second voice session granted")
	}
	if err := e.a.Unkey("voice:1"); err != nil {
		t.Fatal(err)
	}
	// And the reverse.
	if err := e.a.Key(OwnerTNC, TNC, &constSource{name: "tnc", left: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Key("voice:1", Voice, &constSource{name: "v"}); err == nil {
		t.Fatal("voice granted during TNC")
	}
	if err := e.a.Unkey(OwnerTNC); err != nil {
		t.Fatal(err)
	}
}

func TestInterlockBlocksOtherPTTPaths(t *testing.T) {
	e := ready(t)
	if err := e.a.Key("voice:1", Voice, &constSource{name: "v", left: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	err := e.r.Do(func(s *rig.Session) error { return s.SetPTT(true) })
	if rig.CodeOf(err) != rig.ERJCTED {
		t.Fatalf("CAT PTT during a lease = %v, want ERJCTED", err)
	}
	_, err = func() ([]byte, error) {
		var out []byte
		err := e.r.Do(func(s *rig.Session) error {
			var err error
			out, err = s.SendRaw([]byte{0xfe, 0xfe, 0x60, 0xe0, 0x1c, 0x00, 0x01, 0xfd})
			return err
		})
		return out, err
	}()
	if rig.CodeOf(err) != rig.ERJCTED {
		t.Fatalf("raw PTT frame during a lease = %v, want ERJCTED", err)
	}
	_ = e.a.Unkey("voice:1")
	// Without a lease the legacy CAT PTT path works as before (FakeRig).
	if err := e.r.Do(func(s *rig.Session) error { return s.SetPTT(true) }); err != nil {
		t.Fatal(err)
	}
	// ...and a lease is refused while it is keyed.
	if err := e.a.Key("voice:1", Voice, &constSource{name: "v"}); err == nil {
		t.Fatal("lease granted while CAT holds PTT")
	}
	_ = e.r.Do(func(s *rig.Session) error { return s.SetPTT(false) })
}

// TestDrainBeforeUnkey: every queued TNC sample has been written to the
// device when the PTT-off command goes out.
func TestDrainBeforeUnkey(t *testing.T) {
	e := ready(t)
	e.a.SetTNCEnabled(true)
	const queued = 30 * audio.PeriodFrames // 300 ms of frame tail
	src := &constSource{name: "tnc", val: 1234, left: queued}

	var atUnkey int
	var once sync.Once
	e.r.Bus().Subscribe(func(ev rig.Event) {
		if ev.Kind == rig.EventPTT && ev.On != nil && !*ev.On {
			once.Do(func() {
				for i, s := range e.sink.Written() {
					if i%2 == 0 && s == 1234 {
						atUnkey++
					}
				}
			})
		}
	})
	if err := e.a.Key(OwnerTNC, TNC, src); err != nil {
		t.Fatal(err)
	}
	// Direwolf sends T 0 right after writing its last sample — long before
	// the radio-side playback has caught up.
	if err := e.a.Unkey(OwnerTNC); err != nil {
		t.Fatal(err)
	}
	if atUnkey != queued {
		t.Fatalf("at PTT off %d of %d queued samples had been played", atUnkey, queued)
	}
	// Only the left channel (DATA IN) carries TX audio.
	for i, s := range e.sink.Written() {
		if i%2 == 1 && s != 0 {
			t.Fatal("audio on the right channel")
		}
	}
}

// TestReleaseWhenDrained: the TNC unkeys as soon as it has written its burst;
// the radio stays keyed until the audio has played, without holding the rig
// lock, and a new key-up in between keeps the transmitter up.
func TestReleaseWhenDrained(t *testing.T) {
	released := make(chan string, 4)
	e := newEnv(t, opts{allowTX: true, callsign: "XE1ABC", cfg: Config{OnRelease: func(o string, _ Kind, _ string) { released <- o }}})
	e.a.SetEnabled(true)
	e.a.SetTNCEnabled(true)
	src := &constSource{name: "tnc", val: 99, left: 40 * audio.PeriodFrames} // 400 ms queued
	if err := e.a.Key(OwnerTNC, TNC, src); err != nil {
		t.Fatal(err)
	}
	e.a.ReleaseWhenDrained(OwnerTNC)
	// The rig lock is free while draining: another client can query.
	start := time.Now()
	if err := e.r.Do(func(s *rig.Session) error { _, err := s.GetPTT(); return err }); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("rig lock held during the drain (%v)", time.Since(start))
	}
	if !e.radioPTT() {
		t.Fatal("unkeyed before the audio played")
	}
	// Back-to-back: key again before the drain finishes.
	time.Sleep(100 * time.Millisecond)
	if err := e.a.Key(OwnerTNC, TNC, src); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if !e.radioPTT() {
		t.Fatal("re-key during the drain was lost")
	}
	e.a.ReleaseWhenDrained(OwnerTNC)
	select {
	case o := <-released:
		if o != OwnerTNC {
			t.Fatal(o)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never released")
	}
	if e.radioPTT() {
		t.Fatal("still keyed")
	}
}

func TestDeniedWithoutPlaybackDevice(t *testing.T) {
	f := transport.NewFakeRig()
	r, err := rig.New(rig.Config{Transport: transport.NewFakeLink(f, transport.LinkConfig{Timeout: 200 * time.Millisecond}), AllowTransmit: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// The device never opens (e.g. a mistyped --audio-playback card name).
	p := audio.NewPlayer(func() (audio.Sink, error) { return nil, errors.New("no sound card named \"CODE\"") }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.Run(ctx)
	a := New(Config{Rig: r, Player: p, Callsign: func() string { return "XE1ABC" }})
	defer a.Close()
	a.SetEnabled(true)
	a.SetTNCEnabled(true)
	err = a.Key("tnc", TNC, &constSource{name: "tnc"})
	var d *DeniedError
	if !errors.As(err, &d) || !contains(d.Reason, "TX audio device is not available") {
		t.Fatalf("Key = %v, want a denial for the missing device", err)
	}
	f.Snapshot(func(f *transport.FakeRig) {
		if f.PTT {
			t.Fatal("radio keyed without a playback device")
		}
	})
}
