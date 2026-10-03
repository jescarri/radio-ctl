// Package tracker steers the IC-910 through a satellite pass: it keeps the
// downlink receiver and the uplink on Doppler-corrected frequencies, follows
// the operator tuning through a linear transponder (turn either dial and the
// other follows — reversed for inverting transponders), pre-positions the
// radio before AOS and stops at LOS. The channel can be switched while
// tracking (hot swap).
//
// Safety: the tracker only ever changes frequencies and (once, at start)
// applies the transponder setup — satellite mode, modes and the uplink tone —
// through the rig layer and its transmit interlocks. It never keys the
// transmitter. In simulate mode (daemon --read-only) it computes and reports
// everything but sends nothing.
package tracker

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/orbit"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// States of a tracking session.
const (
	StateIdle     = "idle"     // no session
	StateWaiting  = "waiting"  // satellite below the horizon; radio parked on AOS Doppler
	StateTracking = "tracking" // in view; frequencies follow Doppler
	StatePaused   = "paused"   // stopped updating (another program took the uplink, or errors)
	StateEnded    = "ended"    // LOS reached (stop_at_los)
)

// PreAOS is how long before AOS the radio is parked on the AOS frequencies.
const PreAOS = 2 * time.Minute

// maxFMOffset bounds hand-tuning of an FM downlink (drift compensation).
const maxFMOffset = 20_000

// Orbits resolves a satellite's propagator (satdb.Service).
type Orbits interface {
	Orbit(norad int) (*orbit.Sat, error)
}

// Options configure a Tracker.
type Options struct {
	Rig      *rig.Rig
	Store    *store.Store
	Orbits   Orbits
	Simulate bool             // compute only; never touch the radio
	Interval time.Duration    // update period, default 1 s
	Now      func() time.Time // clock (tests)
	OnUpdate func(Status)     // called after every update (WebSocket push)
	Log      *slog.Logger
}

// Config starts a session.
type Config struct {
	SatelliteID   int64 `json:"satellite_id"`
	TransponderID int64 `json:"transponder_id"`
	// DownlinkHz is the position in a linear passband in the satellite's
	// frame (0 = centre). For FM it is the nominal downlink (0 = as stored).
	DownlinkHz uint64 `json:"downlink_hz,omitempty"`
	// StopAtLOS ends the session when the pass ends (default true); false
	// keeps tracking through following passes.
	StopAtLOS *bool `json:"stop_at_los,omitempty"`
}

// Status is the session as reported to clients (every update).
type Status struct {
	State         string      `json:"state"`
	Reason        string      `json:"reason,omitempty"`
	Simulate      bool        `json:"simulate"`
	SatelliteID   int64       `json:"satellite_id,omitempty"`
	TransponderID int64       `json:"transponder_id,omitempty"`
	Satellite     string      `json:"satellite,omitempty"`
	Transponder   string      `json:"transponder,omitempty"`
	NoradID       int         `json:"norad_id,omitempty"`
	Type          string      `json:"type,omitempty"`
	UplinkMode    string      `json:"uplink_mode,omitempty"`
	DownlinkMode  string      `json:"downlink_mode,omitempty"`
	ToneHz        float64     `json:"tone_hz,omitempty"`
	ToneSource    string      `json:"tone_source,omitempty"`
	StopAtLOS     bool        `json:"stop_at_los"`
	Look          *orbit.Look `json:"look,omitempty"`
	Pass          *orbit.Pass `json:"pass,omitempty"`
	// Frequencies in the satellite's frame (what the transponder hears /
	// sends) and on the radio (Doppler corrected).
	DownlinkSatHz   uint64    `json:"downlink_sat_hz,omitempty"`
	UplinkSatHz     uint64    `json:"uplink_sat_hz,omitempty"`
	DownlinkHz      uint64    `json:"downlink_hz,omitempty"`
	UplinkHz        uint64    `json:"uplink_hz,omitempty"`
	DownlinkShiftHz int64     `json:"downlink_shift_hz"`
	UplinkShiftHz   int64     `json:"uplink_shift_hz"`
	DownlinkBand    string    `json:"downlink_band,omitempty"`
	UplinkBand      string    `json:"uplink_band,omitempty"`
	FMOffsetHz      int64     `json:"fm_offset_hz,omitempty"`
	Updates         int       `json:"updates"` // frequency changes sent
	LastError       string    `json:"last_error,omitempty"`
	Started         time.Time `json:"started,omitzero"`
	Updated         time.Time `json:"updated,omitzero"`
}

// Errors returned by Start.
var (
	ErrNoNorad = errors.New("tracker: satellite has no NORAD number; set it to track")
	ErrActive  = errors.New("tracker: not tracking")
)

// Tracker runs at most one session at a time.
type Tracker struct {
	o Options

	mu      sync.Mutex
	status  Status
	sat     store.Satellite
	tp      store.Transponder
	orb     *orbit.Sat
	station orbit.Station
	pass    *orbit.Pass

	downSat  uint64 // linear: passband position; FM: nominal downlink
	fmOffset int64
	lastDown uint64 // last frequencies sent (0 = none yet)
	lastUp   uint64
	lastRR   float64 // range rate used for lastDown
	lastUpRR float64 // range rate used for lastUp
	failures int
	downBand rig.VFO
	upBand   rig.VFO
	// Simplex channels transmit through the duplex offset of the receiver.
	duplexSet bool
	lastShift rig.Shift
	lastOffs  int

	// The published session. t.mu is held across radio I/O (which can take
	// seconds when the radio does not answer), so Status reads this copy
	// instead and OnUpdate runs after t.mu is released: neither the API nor
	// the WebSocket hub ever waits on the radio or takes locks in an order
	// that could deadlock with a tick.
	snapMu      sync.Mutex
	snap        Status
	pubMu       sync.Mutex // keeps publishes in order
	seq, pubSeq uint64
}

// New builds a tracker.
func New(o Options) *Tracker {
	if o.Interval <= 0 {
		o.Interval = time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	idle := Status{State: StateIdle, Simulate: o.Simulate}
	return &Tracker{o: o, status: idle, snap: idle}
}

// SetOnUpdate replaces the update callback (set before Run).
func (t *Tracker) SetOnUpdate(fn func(Status)) {
	t.mu.Lock()
	t.o.OnUpdate = fn
	t.mu.Unlock()
}

// Status returns the session as last published. It never waits for an
// update in progress (and so never for the radio).
func (t *Tracker) Status() Status {
	t.snapMu.Lock()
	defer t.snapMu.Unlock()
	return clone(t.snap)
}

// release publishes the session, unlocks t.mu and then calls OnUpdate.
// Caller holds t.mu.
func (t *Tracker) release() Status {
	s := t.copyStatus()
	t.seq++
	seq, fn := t.seq, t.o.OnUpdate
	t.mu.Unlock()
	t.pubMu.Lock()
	defer t.pubMu.Unlock()
	if seq > t.pubSeq { // an older update finishing late is not pushed over a newer one
		t.pubSeq = seq
		t.snapMu.Lock()
		t.snap = clone(s)
		t.snapMu.Unlock()
		if fn != nil {
			fn(s)
		}
	}
	return s
}

func (t *Tracker) copyStatus() Status { return clone(t.status) }

func clone(s Status) Status {
	if s.Look != nil {
		l := *s.Look
		s.Look = &l
	}
	if s.Pass != nil {
		p := *s.Pass
		s.Pass = &p
	}
	return s
}

func (t *Tracker) active() bool {
	return t.status.State == StateWaiting || t.status.State == StateTracking
}

// Start begins tracking a transponder: the radio is set up (satellite mode,
// modes, tone) and the frequencies follow Doppler from now on. Called while
// a session runs it hot-swaps the channel: the radio is set up for the new
// one at once, with no tick in between steering it to the old one.
func (t *Tracker) Start(cfg Config) (Status, error) {
	t.mu.Lock()
	if err := t.startLocked(cfg); err != nil {
		t.mu.Unlock()
		return Status{}, err
	}
	return t.release(), nil
}

func (t *Tracker) startLocked(cfg Config) error {
	sat, tp, err := t.o.Store.Transponder(cfg.SatelliteID, cfg.TransponderID)
	if err != nil {
		return err
	}
	if sat.NoradID == 0 {
		return ErrNoNorad
	}
	orb, err := t.o.Orbits.Orbit(sat.NoradID)
	if err != nil {
		return err
	}
	st, err := t.o.Store.Station()
	if err != nil {
		return err
	}
	running := t.active() || t.status.State == StatePaused
	stop := true
	if cfg.StopAtLOS != nil {
		stop = *cfg.StopAtLOS
	} else if running {
		stop = t.status.StopAtLOS
	}
	_, down := tp.Tune(cfg.DownlinkHz)
	if tp.Single() && cfg.DownlinkHz != 0 {
		off := int64(cfg.DownlinkHz) - int64(tp.DownlinkLowHz)
		if off < -maxFMOffset || off > maxFMOffset {
			return &store.ValidationError{Msg: fmt.Sprintf("the downlink can be moved by at most %d kHz from %d Hz", maxFMOffset/1000, tp.DownlinkLowHz)}
		}
	}
	if !t.o.Simulate {
		if running && t.tp.SameBand() {
			t.clearDuplex()
		}
		p := store.TransponderPreset(sat, tp, down)
		if _, err := p.Apply(t.o.Rig); err != nil {
			return fmt.Errorf("setting up the radio: %w", err)
		}
	}

	keepPass := running && t.sat.NoradID == sat.NoradID
	t.sat, t.tp, t.orb, t.station = sat, tp, orb, st.Orbit()
	if !keepPass {
		t.pass = nil
	}
	t.downSat, t.fmOffset, t.lastDown, t.lastUp, t.lastRR, t.lastUpRR, t.failures = down, 0, 0, 0, 0, 0, 0
	t.duplexSet, t.lastShift, t.lastOffs = false, rig.ShiftNone, 0
	if tp.Single() {
		t.downSat = tp.DownlinkLowHz
		if cfg.DownlinkHz != 0 {
			t.fmOffset = int64(cfg.DownlinkHz) - int64(tp.DownlinkLowHz)
		}
	}
	t.upBand, t.downBand = rig.VFOSub, rig.VFOMain
	if tp.UplinkBand == "Main" {
		t.upBand, t.downBand = rig.VFOMain, rig.VFOSub
	}
	if tp.SameBand() {
		t.upBand = t.downBand // one receiver, half duplex
	}
	now := t.o.Now()
	t.status = Status{
		State: StateWaiting, Simulate: t.o.Simulate, SatelliteID: sat.ID, TransponderID: tp.ID,
		Satellite: sat.Name, Transponder: tp.Name, NoradID: sat.NoradID, Type: tp.Type,
		UplinkMode: tp.UplinkMode, DownlinkMode: tp.DownlinkMode, ToneHz: tp.ToneHz, ToneSource: tp.ToneSource, StopAtLOS: stop,
		DownlinkBand: t.downBand.String(), UplinkBand: t.upBand.String(), Started: now,
	}
	verb := "started"
	if running {
		verb = "switched"
	}
	t.o.Log.Info("tracker: "+verb, "satellite", sat.Name, "transponder", tp.Name, "simulate", t.o.Simulate)
	t.tickLocked()
	return nil
}

// Stop ends the session. The radio stays where it is (a simplex channel's
// Doppler duplex offset is switched off).
func (t *Tracker) Stop() Status {
	t.mu.Lock()
	if t.status.State != StateIdle {
		t.o.Log.Info("tracker: stopped", "satellite", t.status.Satellite)
		if !t.o.Simulate && t.tp.SameBand() {
			t.clearDuplex()
		}
	}
	t.status = Status{State: StateIdle, Simulate: t.o.Simulate}
	return t.release()
}

// Resume continues a paused session.
func (t *Tracker) Resume() (Status, error) {
	t.mu.Lock()
	if t.status.State != StatePaused {
		defer t.mu.Unlock()
		return t.copyStatus(), &store.ValidationError{Msg: "tracking is not paused"}
	}
	t.status.State, t.status.Reason, t.failures = StateWaiting, "", 0
	t.lastDown, t.lastUp, t.duplexSet = 0, 0, false // re-send both
	t.tickLocked()
	return t.release(), nil
}

// Sync re-centres the session: a linear transponder goes back to the middle
// of its passband, an FM channel to its nominal frequency. Both frequencies
// are sent again, and a paused session resumes.
func (t *Tracker) Sync() (Status, error) {
	t.mu.Lock()
	if !t.active() && t.status.State != StatePaused {
		defer t.mu.Unlock()
		return t.copyStatus(), ErrActive
	}
	_, t.downSat = t.tp.Tune(0)
	t.fmOffset = 0
	if t.status.State == StatePaused {
		t.status.State, t.status.Reason = StateWaiting, ""
	}
	t.failures, t.lastDown, t.lastUp, t.duplexSet = 0, 0, 0, false
	t.o.Log.Info("tracker: sync", "satellite", t.status.Satellite, "transponder", t.status.Transponder)
	t.tickLocked()
	return t.release(), nil
}

// Tune moves the session: for a linear transponder hz is the new position in
// the passband (satellite frame; the uplink follows); for FM it retunes the
// downlink within ±20 kHz of nominal (drift compensation).
func (t *Tracker) Tune(hz uint64) (Status, error) {
	t.mu.Lock()
	if !t.active() && t.status.State != StatePaused {
		defer t.mu.Unlock()
		return t.copyStatus(), ErrActive
	}
	if t.tp.Single() {
		off := int64(hz) - int64(t.tp.DownlinkLowHz)
		if off < -maxFMOffset || off > maxFMOffset {
			defer t.mu.Unlock()
			return t.copyStatus(), &store.ValidationError{Msg: fmt.Sprintf("the downlink can be moved by at most %d kHz from %d Hz", maxFMOffset/1000, t.tp.DownlinkLowHz)}
		}
		t.fmOffset = off
	} else {
		_, t.downSat = t.tp.Tune(hz)
	}
	t.tickLocked()
	return t.release(), nil
}

// Run updates the session every interval until stop is closed.
func (t *Tracker) Run(stop <-chan struct{}) {
	tk := time.NewTicker(t.o.Interval)
	defer tk.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tk.C:
			t.Tick()
		}
	}
}

// Tick runs one update (Run calls it every interval).
func (t *Tracker) Tick() {
	t.mu.Lock()
	if t.tickLocked() {
		t.release()
		return
	}
	t.mu.Unlock()
}

// tickLocked computes the look angles and Doppler and, when the radio is
// due, sends the new frequencies. It reports whether a session was updated
// (the caller publishes it). Caller holds t.mu.
func (t *Tracker) tickLocked() bool {
	if !t.active() {
		return false
	}
	now := t.o.Now()
	defer func() { t.status.Updated = now }()
	t.tickActive(now)
	return true
}

func (t *Tracker) tickActive(now time.Time) {
	look, err := t.orb.Look(t.station, now)
	if err != nil {
		t.pause("orbit: " + err.Error())
		return
	}
	t.status.Look = &look
	if t.pass == nil || now.After(t.pass.LOS) {
		if t.pass != nil && t.status.StopAtLOS && look.El <= 0 {
			t.status.State, t.status.Reason = StateEnded, "pass ended (LOS)"
			t.o.Log.Info("tracker: LOS", "satellite", t.status.Satellite)
			return
		}
		ps, err := t.orb.Passes(t.station, now, now.Add(48*time.Hour), 0)
		if err != nil || len(ps) == 0 {
			t.pause("no pass in the next 48 hours")
			return
		}
		t.pass = &ps[0]
	}
	p := *t.pass
	t.status.Pass = &p

	// Doppler from the live geometry while in view; below the horizon the
	// radio is parked on the AOS Doppler so the first words are heard.
	rr := look.RangeRateKmS
	t.status.State = StateTracking
	if look.El <= 0 {
		t.status.State = StateWaiting
		if aos, err := t.orb.Look(t.station, t.pass.AOS); err == nil {
			rr = aos.RangeRateKmS
		}
	}

	t.followOperator()
	if t.status.State == StatePaused {
		return
	}

	downSat := t.downSat
	if t.tp.Single() {
		downSat = uint64(int64(t.tp.DownlinkLowHz) + t.fmOffset)
	}
	upSat, _ := t.tp.Tune(t.downSat)
	if t.tp.Single() {
		upSat = t.tp.UplinkLowHz // 0 for a beacon
	}
	res := uint64(1)
	if t.tp.DownlinkMode == "FM" {
		res = 100
	}
	down := round(orbit.Doppler(float64(downSat), rr), res)
	resUp := uint64(1)
	if t.tp.UplinkMode == "FM" {
		resUp = 100
	}
	var up uint64
	if upSat != 0 {
		up = round(orbit.UplinkFor(float64(upSat), rr), resUp)
	}
	t.status.DownlinkSatHz, t.status.UplinkSatHz = downSat, upSat
	t.status.DownlinkHz, t.status.UplinkHz = down, up
	t.status.DownlinkShiftHz, t.status.UplinkShiftHz = int64(down)-int64(downSat), int64(up)-int64(upSat)
	receiveOnly := t.tp.ReceiveOnly()
	t.status.FMOffsetHz = t.fmOffset

	// Send only what moved by at least the threshold (keeps the CI-V bus quiet).
	thr := func(res uint64) uint64 { return max(res, 10) }
	sendDown := t.lastDown == 0 || absDiff(down, t.lastDown) >= thr(res)
	sendUp := !receiveOnly && (t.lastUp == 0 || absDiff(up, t.lastUp) >= thr(resUp))
	// Simplex: the transmit frequency is the receive frequency plus the
	// duplex offset, so it is re-set whenever either end moves.
	shift, offs := duplexFor(down, up)
	if t.tp.SameBand() {
		sendUp = !t.duplexSet || shift != t.lastShift || offs != t.lastOffs
	}
	if !sendDown && !sendUp {
		return
	}
	if t.o.Simulate {
		t.lastDown, t.lastUp, t.lastRR, t.lastUpRR = down, up, rr, rr
		t.duplexSet, t.lastShift, t.lastOffs = true, shift, offs
		return
	}
	err = t.o.Rig.Do(func(s *rig.Session) error {
		if sendDown {
			if err := s.SetFreq(t.downBand, down); err != nil {
				return fmt.Errorf("downlink %s: %w", t.downBand, err)
			}
		}
		switch {
		case sendUp && t.tp.SameBand():
			if !t.duplexSet || shift != t.lastShift {
				if err := s.SetRptrShift(t.downBand, shift); err != nil {
					return fmt.Errorf("uplink duplex %s: %w", shift, err)
				}
			}
			if shift != rig.ShiftNone && (!t.duplexSet || offs != t.lastOffs) {
				if err := s.SetRptrOffs(t.downBand, offs); err != nil {
					return fmt.Errorf("uplink offset %d Hz: %w", offs, err)
				}
			}
		case sendUp:
			if err := s.SetFreq(t.upBand, up); err != nil {
				return fmt.Errorf("uplink %s: %w", t.upBand, err)
			}
		}
		return nil
	})
	if err != nil {
		t.failures++
		t.status.LastError = err.Error()
		if t.failures >= 5 {
			t.pause("the radio refused 5 updates in a row: " + err.Error())
		}
		return
	}
	t.failures, t.status.LastError = 0, ""
	if sendDown {
		t.lastDown, t.lastRR = down, rr
		t.status.Updates++
	}
	if sendUp {
		t.lastUp, t.lastUpRR = up, rr
		t.duplexSet, t.lastShift, t.lastOffs = true, shift, offs
		t.status.Updates++
	}
}

// duplexFor is the repeater shift and offset that make a receiver tuned to
// down transmit on up (simplex channels; 100 Hz resolution on the IC-910).
func duplexFor(down, up uint64) (rig.Shift, int) {
	switch d := int64(up) - int64(down); {
	case up == 0 || (d > -100 && d < 100):
		return rig.ShiftNone, 0
	case d > 0:
		return rig.ShiftPlus, int(d / 100 * 100)
	default:
		return rig.ShiftMinus, int(-d / 100 * 100)
	}
}

// clearDuplex switches off the duplex offset a simplex session set, so the
// receiver does not keep transmitting off frequency after it. Caller holds
// t.mu.
func (t *Tracker) clearDuplex() {
	if !t.duplexSet || t.lastShift == rig.ShiftNone {
		return
	}
	if err := t.o.Rig.Do(func(s *rig.Session) error { return s.SetRptrShift(t.downBand, rig.ShiftNone) }); err != nil {
		t.o.Log.Warn("tracker: clearing the simplex duplex offset", "err", err)
	}
	t.duplexSet = false
}

// followOperator reads both frequencies back from the radio and compares
// them with what was last sent. A moved downlink means the operator tuned
// (front-panel dial, web console or another client): the passband position
// follows and the uplink is re-computed. On a linear transponder a moved
// uplink is followed the same way — turning the TX dial moves the downlink.
// A moved uplink on an FM channel means another program is steering the
// radio: the session pauses rather than fighting it.
//
// The frequencies are read over CAT rather than taken from the transceive
// cache: a transceive broadcast does not say which receiver it came from, so
// a turn of the TX dial could be filed under the wrong one.
func (t *Tracker) followOperator() {
	if t.o.Simulate || t.lastDown == 0 {
		return
	}
	// The uplink is read back (a select/read/restore of its receiver) only
	// where turning the TX dial is followed: a linear passband. On FM the
	// radio's transceive reports, filed by band, are enough to notice another
	// program taking the uplink.
	readUp := !t.tp.Single() && t.lastUp != 0
	cacheUp := !readUp && !t.tp.ReceiveOnly() && !t.tp.SameBand() && t.lastUp != 0
	var down, up uint64
	err := t.o.Rig.Do(func(s *rig.Session) error {
		var err error
		if down, err = s.GetFreq(t.downBand); err != nil || !readUp {
			return err
		}
		up, err = s.GetFreq(t.upBand)
		return err
	})
	if err != nil { // fall back to what the radio last reported
		t.o.Log.Debug("tracker: reading the radio back", "err", err)
		t.failures++
		t.status.LastError = err.Error()
		if t.failures >= 5 {
			t.pause("the radio is not answering: " + err.Error())
			return
		}
		snap := t.o.Rig.Snapshot()
		down, up = snap.Bands[t.downBand.String()].FreqHz, 0
		if readUp {
			up = snap.Bands[t.upBand.String()].FreqHz
		}
	}
	if cacheUp {
		up = t.o.Rig.Snapshot().Bands[t.upBand.String()].FreqHz
	}
	movedDown := down != 0 && absDiff(down, t.lastDown) > 5
	movedUp := (readUp || cacheUp) && up != 0 && absDiff(up, t.lastUp) > 5
	switch {
	case movedDown:
		// Back out the Doppler that was applied to find the satellite-frame
		// frequency the operator tuned to. If the radio moved the uplink
		// too (its own satellite tracking) the computed uplink replaces it.
		sat := float64(down) / (1 - t.lastRR/orbit.SpeedOfLight)
		if t.tp.Single() {
			off := int64(math.Round(sat)) - int64(t.tp.DownlinkLowHz)
			t.fmOffset = max(-maxFMOffset, min(maxFMOffset, off))
		} else {
			_, t.downSat = t.tp.Tune(uint64(math.Round(sat)))
		}
		t.lastDown = down // the radio is already there
	case movedUp && !t.tp.Single():
		// The operator turned the uplink (TX) dial: the satellite-frame
		// uplink maps back to a passband position and the downlink follows.
		sat := float64(up) * (1 - t.lastUpRR/orbit.SpeedOfLight)
		_, t.downSat = t.tp.TuneUplink(uint64(math.Round(sat)))
		t.lastUp = up // the radio is already there
	case movedUp:
		t.pause(fmt.Sprintf("the uplink (%s) was changed to %.6f MHz by someone else; resume to take it back",
			t.upBand, float64(up)/1e6))
	}
}

func (t *Tracker) pause(reason string) {
	t.status.State, t.status.Reason = StatePaused, reason
	t.o.Log.Warn("tracker: paused", "satellite", t.status.Satellite, "reason", reason)
}

func round(hz float64, res uint64) uint64 {
	return uint64(math.Round(hz/float64(res))) * res
}

func absDiff(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return b - a
}
