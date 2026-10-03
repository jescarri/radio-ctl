package tracker

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/orbit"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/satdb"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// An RS-44 pass over the reference station (see internal/orbit/testdata):
// AOS 11:56:04, max 65° at 12:07:19, LOS 12:17:41 UTC.
var (
	rs44AOS = time.Date(2026, 9, 30, 11, 56, 4, 0, time.UTC)
	rs44LOS = time.Date(2026, 9, 30, 12, 17, 41, 0, time.UTC)
)

type env struct {
	t    *testing.T
	rig  *rig.Rig
	fake *transport.FakeRig
	st   *store.Store
	sats *satdb.Service
	tr   *Tracker
	now  time.Time
	mu   sync.Mutex
	pub  []Status
	rs44 store.Satellite
	so50 store.Satellite
}

func newEnv(t *testing.T, simulate bool) *env {
	t.Helper()
	e := &env{t: t, now: rs44AOS.Add(4 * time.Minute)}
	e.fake = transport.NewFakeRig()
	link := transport.NewFakeLink(e.fake, transport.LinkConfig{Guard: transport.NoTransmitGuard, Timeout: 300 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Open(false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	e.rig = r

	st, _, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Seed(); err != nil {
		t.Fatal(err)
	}
	e.st = st
	b, err := os.ReadFile("../orbit/testdata/amateur.tle")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutTLEs(satdb.ParseTLEs(string(b), time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutStation(store.Station{Lat: 19.4326, Lon: -99.1332, AltM: 2240}); err != nil {
		t.Fatal(err)
	}
	if e.sats, err = satdb.New(st, satdb.Config{Offline: true}, nil); err != nil {
		t.Fatal(err)
	}
	e.rs44, _ = st.SatelliteByName("RS-44")
	e.so50, _ = st.SatelliteByName("SO-50")
	e.tr = New(Options{Rig: r, Store: st, Orbits: e.sats, Simulate: simulate,
		Now:      func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now },
		OnUpdate: func(s Status) { e.mu.Lock(); e.pub = append(e.pub, s); e.mu.Unlock() }})
	return e
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func (e *env) radio(band int) uint64 {
	var hz uint64
	e.fake.Snapshot(func(f *transport.FakeRig) { b := f.Bands[band]; hz = b.VFO[b.Cur].Freq })
	return hz
}

func (e *env) look() orbit.Look {
	o, _ := e.sats.Orbit(44909)
	l, _ := o.Look(orbit.Station{Lat: 19.4326, Lon: -99.1332, AltM: 2240}, e.now)
	return l
}

// noTransmit asserts no PTT or CW frame ever reached the emulator.
func (e *env) noTransmit() {
	e.t.Helper()
	e.fake.Snapshot(func(f *transport.FakeRig) {
		if f.PTT || len(f.CW) > 0 {
			e.t.Fatalf("transmitter keyed: ptt=%v cw=%v", f.PTT, f.CW)
		}
		for _, fr := range f.Received {
			if len(fr) > 4 && (fr[4] == civ.C_CTL_PTT || fr[4] == civ.C_SEND_CW) {
				e.t.Fatalf("transmit frame reached the radio: % x", fr)
			}
		}
	})
}

func TestTrackLinearInverting(t *testing.T) {
	e := newEnv(t, false)
	st, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != StateTracking || st.Look == nil || st.Look.El <= 0 || st.Pass == nil || !st.Pass.AOS.Equal(rs44AOS) {
		t.Fatalf("status %+v", st)
	}
	var sat bool
	e.fake.Snapshot(func(f *transport.FakeRig) { sat = f.SatMode })
	if !sat {
		t.Fatal("satellite mode not switched on")
	}
	// Centre of the passband; downlink on Main (UplinkBand Sub by default).
	if st.DownlinkSatHz != 435_640_000 || st.UplinkSatHz != 145_965_000 || st.DownlinkBand != "Main" || st.UplinkBand != "Sub" {
		t.Fatalf("frequencies %+v", st)
	}
	l := e.look()
	wantDown := uint64(orbit.Doppler(435_640_000, l.RangeRateKmS) + 0.5)
	wantUp := uint64(orbit.UplinkFor(145_965_000, l.RangeRateKmS) + 0.5)
	if st.DownlinkHz != wantDown || st.UplinkHz != wantUp {
		t.Fatalf("doppler: down %d want %d, up %d want %d", st.DownlinkHz, wantDown, st.UplinkHz, wantUp)
	}
	// Approaching (before TCA): heard high, transmit low.
	if st.DownlinkShiftHz <= 5000 || st.UplinkShiftHz >= -1000 {
		t.Fatalf("shifts %+d / %+d", st.DownlinkShiftHz, st.UplinkShiftHz)
	}
	if e.radio(0) != wantDown || e.radio(1) != wantUp {
		t.Fatalf("radio at %d / %d, want %d / %d", e.radio(0), e.radio(1), wantDown, wantUp)
	}

	// One second later the Doppler moved a few Hz: 70 cm changes by more
	// than the 10 Hz threshold near TCA, 2 m may not; nothing else is sent.
	updates := st.Updates
	e.advance(time.Second)
	e.tr.Tick()
	st = e.tr.Status()
	if st.Updates < updates || st.Updates > updates+2 {
		t.Fatalf("updates %d → %d", updates, st.Updates)
	}

	// The operator tunes the downlink 2 kHz up (through the API or another
	// client): the passband position follows and the inverting uplink moves
	// 2 kHz down.
	before := st
	if err := e.rig.Do(func(s *rig.Session) error { return s.SetFreq(rig.VFOMain, st.DownlinkHz+2000) }); err != nil {
		t.Fatal(err)
	}
	e.tr.Tick()
	st = e.tr.Status()
	if d := int64(st.DownlinkSatHz) - int64(before.DownlinkSatHz); d < 1995 || d > 2005 {
		t.Fatalf("passband moved %d Hz", d)
	}
	if d := int64(st.UplinkSatHz) - int64(before.UplinkSatHz); d > -1995 || d < -2005 {
		t.Fatalf("inverting uplink moved %d Hz", d)
	}
	if st.State != StateTracking {
		t.Fatalf("state %s: %s", st.State, st.Reason)
	}

	// Explicit tune (the web console's passband tuner), clamped to the edge.
	st, err = e.tr.Tune(435_700_000)
	if err != nil || st.DownlinkSatHz != 435_670_000 || st.UplinkSatHz != 145_935_000 {
		t.Fatalf("tune: %v %+v", err, st)
	}

	// The operator turns the uplink (TX) dial 3 kHz up on the front panel
	// (no transceive broadcast reaches us): tracking continues, and on the
	// inverting transponder the passband position moves 3 kHz down.
	before = st
	e.fake.Snapshot(func(f *transport.FakeRig) { b := &f.Bands[1]; b.VFO[b.Cur].Freq = st.UplinkHz + 3000 })
	e.tr.Tick()
	st = e.tr.Status()
	if st.State != StateTracking {
		t.Fatalf("uplink dial paused tracking: %+v", st)
	}
	if d := int64(st.UplinkSatHz) - int64(before.UplinkSatHz); d < 2995 || d > 3005 {
		t.Fatalf("uplink moved %d Hz in the satellite frame", d)
	}
	if d := int64(st.DownlinkSatHz) - int64(before.DownlinkSatHz); d > -2995 || d < -3005 {
		t.Fatalf("inverting downlink moved %d Hz", d)
	}
	if e.radio(0) != st.DownlinkHz {
		t.Fatalf("downlink not re-tuned: radio %d status %d", e.radio(0), st.DownlinkHz)
	}
	// The next second the uplink keeps following Doppler from there.
	e.advance(time.Second)
	e.tr.Tick()
	if st = e.tr.Status(); st.State != StateTracking || absDiff(e.radio(1), st.UplinkHz) >= 10 {
		t.Fatalf("after uplink dial: %+v radio %d", st, e.radio(1))
	}

	// The front-panel downlink dial (with a transceive broadcast) is
	// followed too.
	before = st
	e.fake.TurnDial(st.DownlinkHz - 1500)
	time.Sleep(20 * time.Millisecond)
	e.tr.Tick()
	st = e.tr.Status()
	if d := int64(st.DownlinkSatHz) - int64(before.DownlinkSatHz); st.State != StateTracking || d < -1505 || d > -1495 {
		t.Fatalf("downlink dial: moved %d, %+v", d, st)
	}

	// SYNC: back to the middle of the passband, both frequencies re-sent.
	if st, err = e.tr.Sync(); err != nil || st.DownlinkSatHz != 435_640_000 || st.UplinkSatHz != 145_965_000 ||
		e.radio(0) != st.DownlinkHz || e.radio(1) != st.UplinkHz {
		t.Fatalf("sync: %v %+v radio %d/%d", err, st, e.radio(0), e.radio(1))
	}

	// Through TCA the downlink shift changes sign.
	e.mu.Lock()
	e.now = rs44LOS.Add(-time.Minute)
	e.mu.Unlock()
	e.tr.Tick()
	if st = e.tr.Status(); st.DownlinkShiftHz >= 0 || st.UplinkShiftHz <= 0 {
		t.Fatalf("receding shifts %+d / %+d", st.DownlinkShiftHz, st.UplinkShiftHz)
	}
	// LOS ends the session.
	e.advance(2 * time.Minute)
	e.tr.Tick()
	if st = e.tr.Status(); st.State != StateEnded {
		t.Fatalf("after LOS: %+v", st)
	}
	if len(e.pub) == 0 {
		t.Fatal("no status published")
	}
	if st := e.tr.Stop(); st.State != StateIdle {
		t.Fatalf("stop %+v", st)
	}
	e.noTransmit()
}

func TestWaitingParksOnAOSDoppler(t *testing.T) {
	e := newEnv(t, false)
	e.now = rs44AOS.Add(-10 * time.Minute)
	f := false
	st, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID, StopAtLOS: &f})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != StateWaiting || !st.Pass.AOS.Equal(rs44AOS) || st.StopAtLOS {
		t.Fatalf("%+v", st)
	}
	o, _ := e.sats.Orbit(44909)
	aos, _ := o.Look(orbit.Station{Lat: 19.4326, Lon: -99.1332, AltM: 2240}, rs44AOS)
	if want := uint64(orbit.Doppler(435_640_000, aos.RangeRateKmS) + 0.5); st.DownlinkHz != want || e.radio(0) != want {
		t.Fatalf("parked at %d (radio %d), want AOS doppler %d", st.DownlinkHz, e.radio(0), want)
	}
	// Continuous mode: after LOS it waits for the next pass.
	e.now = rs44LOS.Add(time.Minute)
	e.tr.Tick()
	if st = e.tr.Status(); st.State != StateWaiting || !st.Pass.AOS.After(rs44LOS) {
		t.Fatalf("continuous: %+v", st)
	}
}

func TestFMDriftTuning(t *testing.T) {
	e := newEnv(t, false)
	// SO-50 needs its own pass; any time works for the maths — use now and
	// accept waiting or tracking.
	st, err := e.tr.Start(Config{SatelliteID: e.so50.ID, TransponderID: e.so50.Transponders[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if st.DownlinkSatHz != 436_795_000 || st.UplinkSatHz != 145_850_000 || st.DownlinkHz%100 != 0 || st.UplinkHz%100 != 0 {
		t.Fatalf("FM %+v", st)
	}
	if st, err = e.tr.Tune(436_793_000); err != nil || st.FMOffsetHz != -2000 || st.DownlinkSatHz != 436_793_000 || st.UplinkSatHz != 145_850_000 {
		t.Fatalf("FM tune: %v %+v", err, st)
	}
	var ve *store.ValidationError
	if _, err := e.tr.Tune(436_900_000); !errors.As(err, &ve) {
		t.Fatalf("FM tune beyond 20 kHz: %v", err)
	}

	// An FM uplink has no passband to follow: another program moving it
	// pauses the session instead of fighting it.
	if err := e.rig.Do(func(s *rig.Session) error { return s.SetFreq(rig.VFOSub, 145_900_000) }); err != nil {
		t.Fatal(err)
	}
	e.tr.Tick()
	if st = e.tr.Status(); st.State != StatePaused || !strings.Contains(st.Reason, "uplink") {
		t.Fatalf("not paused: %+v", st)
	}
	e.advance(time.Second)
	e.tr.Tick()
	if e.radio(1) != 145_900_000 {
		t.Fatal("paused tracker still steering the uplink")
	}
	if st, err = e.tr.Resume(); err != nil || st.State == StatePaused || e.radio(1) != st.UplinkHz {
		t.Fatalf("resume: %v %+v radio %d", err, st, e.radio(1))
	}
	// SYNC also resumes a paused session, on the nominal frequency.
	e.tr.Tune(436_797_000)
	e.rig.Do(func(s *rig.Session) error { return s.SetFreq(rig.VFOSub, 145_900_000) })
	e.tr.Tick()
	if st, err = e.tr.Sync(); err != nil || st.State == StatePaused || st.FMOffsetHz != 0 || st.DownlinkSatHz != 436_795_000 ||
		e.radio(1) != st.UplinkHz {
		t.Fatalf("sync: %v %+v", err, st)
	}
}

func TestHotSwapTransponder(t *testing.T) {
	e := newEnv(t, false)
	sat, err := e.st.UpdateSatellite(e.rs44.ID, store.Satellite{Name: "RS-44", NoradID: 44909, Transponders: append(
		e.rs44.Transponders, store.Transponder{Name: "FM test", Type: store.TypeFM, UplinkLowHz: 145_990_000,
			DownlinkLowHz: 435_800_000, ToneHz: 67})})
	if err != nil {
		t.Fatal(err)
	}
	f := false
	if _, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: sat.Transponders[0].ID, StopAtLOS: &f}); err != nil {
		t.Fatal(err)
	}
	// A tick runs concurrently with the switch, as the Run loop would.
	done := make(chan struct{})
	go func() { e.tr.Tick(); close(done) }()
	st, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: sat.Transponders[1].ID})
	<-done
	if err != nil {
		t.Fatal(err)
	}
	e.tr.Tick()
	st = e.tr.Status()
	if st.TransponderID != sat.Transponders[1].ID || st.State != StateTracking || st.StopAtLOS {
		t.Fatalf("switched: %+v", st)
	}
	var mainMode, subMode byte
	e.fake.Snapshot(func(f *transport.FakeRig) {
		mainMode = f.Bands[0].VFO[f.Bands[0].Cur].Mode
		subMode = f.Bands[1].VFO[f.Bands[1].Cur].Mode
	})
	if e.radio(0) != st.DownlinkHz || e.radio(1) != st.UplinkHz || mainMode != byte(civ.ModeFM) || subMode != byte(civ.ModeFM) {
		t.Fatalf("radio not switched: %d/%d modes %x/%x, want %d/%d FM", e.radio(0), e.radio(1), mainMode, subMode, st.DownlinkHz, st.UplinkHz)
	}
	// And back to the linear transponder.
	if st, err = e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: sat.Transponders[0].ID}); err != nil ||
		st.DownlinkSatHz != 435_640_000 || e.radio(0) != st.DownlinkHz || e.radio(1) != st.UplinkHz {
		t.Fatalf("back: %v %+v", err, st)
	}
	e.noTransmit()
}

func TestTrackSimplexDigipeater(t *testing.T) {
	e := newEnv(t, false)
	// RS-44's orbit with an ISS-style APRS digipeater: 145.825 both ways.
	sat, err := e.st.UpdateSatellite(e.rs44.ID, store.Satellite{Name: "RS-44", NoradID: 44909, Transponders: append(
		e.rs44.Transponders, store.Transponder{Name: "APRS", Type: store.TypeSimplex, DownlinkLowHz: 145_825_000})})
	if err != nil {
		t.Fatal(err)
	}
	aprs := sat.Transponders[1]
	if aprs.UplinkLowHz != 145_825_000 || aprs.ReceiveOnly() {
		t.Fatalf("simplex %+v", aprs)
	}
	st, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: aprs.ID})
	if err != nil {
		t.Fatal(err)
	}
	l := e.look()
	wantDown := uint64(orbit.Doppler(145_825_000, l.RangeRateKmS)/100+0.5) * 100
	wantUp := uint64(orbit.UplinkFor(145_825_000, l.RangeRateKmS)/100+0.5) * 100
	if st.DownlinkHz != wantDown || st.UplinkHz != wantUp || st.UplinkBand != st.DownlinkBand {
		t.Fatalf("simplex: %+v want %d/%d", st, wantDown, wantUp)
	}
	// One receiver out of satellite mode; it transmits through the duplex
	// offset (approaching: transmit below the receive frequency).
	var satMode bool
	var duplex byte
	var offs, rx uint64
	e.fake.Snapshot(func(f *transport.FakeRig) {
		satMode = f.SatMode
		for _, b := range f.Bands {
			if hz := b.VFO[b.Cur].Freq; hz/100_000_000 == 1 {
				duplex, offs, rx = b.Duplex, b.OffsetHz, hz
			}
		}
	})
	if satMode || rx != wantDown || duplex != civ.S_SPL_DUP_NEG || offs != wantDown-wantUp {
		t.Fatalf("radio: sat %v rx %d duplex %x offset %d (want %d)", satMode, rx, duplex, offs, wantDown-wantUp)
	}
	// Stop switches the Doppler duplex off.
	e.tr.Stop()
	e.fake.Snapshot(func(f *transport.FakeRig) {
		for _, b := range f.Bands {
			if b.VFO[b.Cur].Freq/100_000_000 == 1 {
				duplex = b.Duplex
			}
		}
	})
	if duplex != civ.S_SPL_SIMPLEX {
		t.Fatalf("duplex left on after stop: %x", duplex)
	}
	e.noTransmit()
}

func TestSimulateNeverTouchesTheRadio(t *testing.T) {
	e := newEnv(t, true)
	var before int
	var main, sub uint64
	e.fake.Snapshot(func(f *transport.FakeRig) { before = len(f.Received) })
	main, sub = e.radio(0), e.radio(1)
	st, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		e.advance(time.Second)
		e.tr.Tick()
	}
	var after int
	var sat bool
	e.fake.Snapshot(func(f *transport.FakeRig) { after = len(f.Received); sat = f.SatMode })
	if after != before || sat || e.radio(0) != main || e.radio(1) != sub {
		t.Fatalf("simulate mode sent %d frames", after-before)
	}
	if !st.Simulate || st.DownlinkHz == 0 || st.State != StateTracking {
		t.Fatalf("%+v", st)
	}
}

func TestStartErrors(t *testing.T) {
	e := newEnv(t, false)
	if _, err := e.tr.Start(Config{SatelliteID: 999, TransponderID: 1}); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	// No elements for this satellite.
	sat, err := e.st.CreateSatellite(store.Satellite{Name: "NoTLE", NoradID: 99999, Transponders: []store.Transponder{
		{Name: "FM", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_900_000}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: sat.Transponders[0].ID}); !errors.Is(err, satdb.ErrNoTLE) {
		t.Fatal(err)
	}
	sat.NoradID = 0
	sat, _ = e.st.UpdateSatellite(sat.ID, sat)
	if _, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: sat.Transponders[0].ID}); !errors.Is(err, ErrNoNorad) {
		t.Fatal(err)
	}
	// No station.
	e.st.PutSettings(map[string]any{store.StationKey: nil})
	if _, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID}); !errors.Is(err, store.ErrNoStation) {
		t.Fatal(err)
	}
	if _, err := e.tr.Tune(435_640_000); !errors.Is(err, ErrActive) {
		t.Fatal(err)
	}
	if _, err := e.tr.Resume(); err == nil {
		t.Fatal("resume while idle")
	}
}

func TestRunLoop(t *testing.T) {
	e := newEnv(t, true)
	e.tr.o.Interval = 5 * time.Millisecond
	if _, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID}); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { e.tr.Run(stop); close(done) }()
	time.Sleep(40 * time.Millisecond)
	close(stop)
	<-done
	e.mu.Lock()
	n := len(e.pub)
	e.mu.Unlock()
	if n < 3 {
		t.Fatalf("run loop published %d updates", n)
	}
}

func TestTrackBeaconReceiveOnly(t *testing.T) {
	e := newEnv(t, false)
	sat, err := e.st.UpdateSatellite(e.rs44.ID, store.Satellite{Name: "RS-44", NoradID: 44909, Transponders: append(
		e.rs44.Transponders, store.Transponder{Name: "Beacon", Type: store.TypeBeacon, DownlinkLowHz: 435_605_000})})
	if err != nil {
		t.Fatal(err)
	}
	beacon := sat.Transponders[1]
	// Track the transponder first (Main on 70 cm, Sub on 2 m), then switch to
	// the beacon on the downlink band: only Main moves.
	if _, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: sat.Transponders[0].ID}); err != nil {
		t.Fatal(err)
	}
	sub := e.radio(1)
	var satBefore bool
	e.fake.Snapshot(func(f *transport.FakeRig) { satBefore = f.SatMode })
	st, err := e.tr.Start(Config{SatelliteID: sat.ID, TransponderID: beacon.ID})
	if err != nil {
		t.Fatal(err)
	}
	l := e.look()
	want := uint64(orbit.Doppler(435_605_000, l.RangeRateKmS) + 0.5)
	if st.DownlinkHz != want || e.radio(0) != want || st.UplinkHz != 0 || st.Type != store.TypeBeacon {
		t.Fatalf("beacon: %+v (radio %d, want %d)", st, e.radio(0), want)
	}
	var satAfter bool
	e.fake.Snapshot(func(f *transport.FakeRig) { satAfter = f.SatMode })
	if e.radio(1) != sub || satAfter != satBefore {
		t.Fatalf("receive-only tracking touched the other receiver or satellite mode: sub %d→%d sat %v→%v", sub, e.radio(1), satBefore, satAfter)
	}
	// Another program moving the other receiver is not "our uplink": no pause.
	if err := e.rig.Do(func(s *rig.Session) error { return s.SetFreq(rig.VFOSub, 145_900_000) }); err != nil {
		t.Fatal(err)
	}
	e.advance(time.Second)
	e.tr.Tick()
	if st = e.tr.Status(); st.State != StateTracking {
		t.Fatalf("beacon tracking paused: %+v", st)
	}
	// Drift tuning works like FM.
	if st, err = e.tr.Tune(435_606_000); err != nil || st.FMOffsetHz != 1000 {
		t.Fatalf("tune %v %+v", err, st)
	}
	e.noTransmit()
}

// The WebSocket hub reads the tracker's status while holding its own lock,
// and the tracker's updates reach the hub through OnUpdate and radio events.
// Neither may wait on the other: status reads never block on a tick in
// progress, and OnUpdate runs outside the tracker's lock.
func TestStatusNeverWaitsOnTheRadio(t *testing.T) {
	e := newEnv(t, false)
	var hubMu sync.Mutex // stands in for the WebSocket hub's lock
	e.tr.SetOnUpdate(func(Status) {
		hubMu.Lock()
		defer hubMu.Unlock()
		_ = e.tr.Status() // a subscriber may ask for the status
	})
	if _, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID}); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // ticks and a hot swap back and forth
		defer wg.Done()
		for i := 0; i < 20; i++ {
			e.advance(time.Second)
			e.tr.Tick()
			e.tr.Sync()
		}
	}()
	go func() { // browsers (re)connecting: hub lock, then tracker status
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			hubMu.Lock()
			_ = e.tr.Status()
			hubMu.Unlock()
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			e.advance(time.Second)
			e.tr.Tick()
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock between status readers and tracker updates")
	}
	close(stop)
	wg.Wait()

	// While a tick holds the tracker on the radio, status is still served.
	e.tr.mu.Lock()
	got := make(chan Status, 1)
	go func() { got <- e.tr.Status() }()
	select {
	case st := <-got:
		if st.State != StateTracking {
			t.Fatalf("status %+v", st)
		}
	case <-time.After(time.Second):
		t.Fatal("Status waited for the tracker lock")
	}
	e.tr.mu.Unlock()
}

// Tracking must not make the console's MAIN/SUB marker flap: the tracker's
// temporary band swaps are not announced, and on FM a quiet tick does not
// switch bands on the radio at all.
func TestTrackingDoesNotFlapTheSelectedBand(t *testing.T) {
	e := newEnv(t, false)
	if _, err := e.tr.Start(Config{SatelliteID: e.so50.ID, TransponderID: e.so50.Transponders[0].ID}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var vfoEvents int
	e.rig.Bus().Subscribe(func(ev rig.Event) {
		if ev.Kind == rig.EventVFO {
			mu.Lock()
			vfoEvents++
			mu.Unlock()
		}
	})
	selects := func() (n int) {
		e.fake.Snapshot(func(f *transport.FakeRig) {
			for _, fr := range f.Received {
				if len(fr) > 4 && fr[4] == civ.C_SET_VFO {
					n++
				}
			}
		})
		return n
	}
	before := selects()
	for range 5 { // FM, Doppler moving < 100 Hz per tick: nothing to send
		e.tr.Tick()
	}
	if n := selects() - before; n != 0 {
		t.Fatalf("FM ticks switched bands %d times", n)
	}
	// A linear transponder reads its uplink back every tick (select/restore),
	// but quietly.
	if _, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	vfoEvents = 0
	mu.Unlock()
	for range 5 {
		e.advance(time.Second)
		e.tr.Tick()
	}
	mu.Lock()
	defer mu.Unlock()
	if vfoEvents != 0 {
		t.Fatalf("%d MAIN/SUB change events during tracking", vfoEvents)
	}
	if b := e.rig.Snapshot().Band; b != "Main" {
		t.Fatalf("selected band after ticks: %s", b)
	}
}

// A transceive report of a dial turn is filed under the receiver on that
// frequency's band, not whichever receiver is selected.
func TestDialReportFiledByBand(t *testing.T) {
	e := newEnv(t, false)
	if _, err := e.tr.Start(Config{SatelliteID: e.rs44.ID, TransponderID: e.rs44.Transponders[0].ID}); err != nil {
		t.Fatal(err)
	}
	main := e.rig.Snapshot().Bands["Main"].FreqHz // 70 cm downlink; Main is selected
	// The operator turns the SUB (2 m) dial and the radio reports it.
	e.fake.Snapshot(func(f *transport.FakeRig) { f.CurBand = 1 })
	e.fake.TurnDial(145_950_000)
	e.fake.Snapshot(func(f *transport.FakeRig) { f.CurBand = 0 })
	deadline := time.Now().Add(time.Second)
	for e.rig.Snapshot().Bands["Sub"].FreqHz != 145_950_000 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	snap := e.rig.Snapshot()
	if snap.Bands["Sub"].FreqHz != 145_950_000 || snap.Bands["Main"].FreqHz != main {
		t.Fatalf("filed wrong: Main %d (was %d) Sub %d", snap.Bands["Main"].FreqHz, main, snap.Bands["Sub"].FreqHz)
	}
}
