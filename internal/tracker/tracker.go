// Package tracker steers the IC-910 through a satellite pass: it keeps the
// downlink receiver and the uplink on Doppler-corrected frequencies, follows
// the operator tuning through a linear transponder (turn the downlink dial,
// the uplink follows — reversed for inverting transponders), pre-positions
// the radio before AOS and stops at LOS.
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
	failures int
	downBand rig.VFO
	upBand   rig.VFO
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
	return &Tracker{o: o, status: Status{State: StateIdle, Simulate: o.Simulate}}
}

// SetOnUpdate replaces the update callback (set before Run).
func (t *Tracker) SetOnUpdate(fn func(Status)) {
	t.mu.Lock()
	t.o.OnUpdate = fn
	t.mu.Unlock()
}

// Status returns the current session.
func (t *Tracker) Status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.copyStatus()
}

func (t *Tracker) copyStatus() Status {
	s := t.status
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
// modes, tone) and the frequencies follow Doppler from now on.
func (t *Tracker) Start(cfg Config) (Status, error) {
	sat, tp, err := t.o.Store.Transponder(cfg.SatelliteID, cfg.TransponderID)
	if err != nil {
		return Status{}, err
	}
	if sat.NoradID == 0 {
		return Status{}, ErrNoNorad
	}
	orb, err := t.o.Orbits.Orbit(sat.NoradID)
	if err != nil {
		return Status{}, err
	}
	st, err := t.o.Store.Station()
	if err != nil {
		return Status{}, err
	}
	stop := true
	if cfg.StopAtLOS != nil {
		stop = *cfg.StopAtLOS
	}
	_, down := tp.Tune(cfg.DownlinkHz)
	if tp.Single() && cfg.DownlinkHz != 0 {
		off := int64(cfg.DownlinkHz) - int64(tp.DownlinkLowHz)
		if off < -maxFMOffset || off > maxFMOffset {
			return Status{}, &store.ValidationError{Msg: fmt.Sprintf("the downlink can be moved by at most %d kHz from %d Hz", maxFMOffset/1000, tp.DownlinkLowHz)}
		}
	}
	if !t.o.Simulate {
		p := store.TransponderPreset(sat, tp, down)
		if _, err := p.Apply(t.o.Rig); err != nil {
			return Status{}, fmt.Errorf("setting up the radio: %w", err)
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.sat, t.tp, t.orb, t.station, t.pass = sat, tp, orb, st.Orbit(), nil
	t.downSat, t.fmOffset, t.lastDown, t.lastUp, t.lastRR, t.failures = down, 0, 0, 0, 0, 0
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
	now := t.o.Now()
	t.status = Status{
		State: StateWaiting, Simulate: t.o.Simulate, SatelliteID: sat.ID, TransponderID: tp.ID,
		Satellite: sat.Name, Transponder: tp.Name, NoradID: sat.NoradID, Type: tp.Type,
		UplinkMode: tp.UplinkMode, DownlinkMode: tp.DownlinkMode, ToneHz: tp.ToneHz, ToneSource: tp.ToneSource, StopAtLOS: stop,
		DownlinkBand: t.downBand.String(), UplinkBand: t.upBand.String(), Started: now,
	}
	t.o.Log.Info("tracker: started", "satellite", sat.Name, "transponder", tp.Name, "simulate", t.o.Simulate)
	t.tickLocked()
	return t.copyStatus(), nil
}

// Stop ends the session. The radio stays where it is.
func (t *Tracker) Stop() Status {
	t.mu.Lock()
	if t.status.State != StateIdle {
		t.o.Log.Info("tracker: stopped", "satellite", t.status.Satellite)
	}
	t.status = Status{State: StateIdle, Simulate: t.o.Simulate}
	s := t.copyStatus()
	t.mu.Unlock()
	t.publish(s)
	return s
}

// Resume continues a paused session.
func (t *Tracker) Resume() (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status.State != StatePaused {
		return t.copyStatus(), &store.ValidationError{Msg: "tracking is not paused"}
	}
	t.status.State, t.status.Reason, t.failures = StateWaiting, "", 0
	t.lastDown, t.lastUp = 0, 0 // re-send both
	t.tickLocked()
	return t.copyStatus(), nil
}

// Tune moves the session: for a linear transponder hz is the new position in
// the passband (satellite frame; the uplink follows); for FM it retunes the
// downlink within ±20 kHz of nominal (drift compensation).
func (t *Tracker) Tune(hz uint64) (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active() && t.status.State != StatePaused {
		return t.copyStatus(), ErrActive
	}
	if t.tp.Single() {
		off := int64(hz) - int64(t.tp.DownlinkLowHz)
		if off < -maxFMOffset || off > maxFMOffset {
			return t.copyStatus(), &store.ValidationError{Msg: fmt.Sprintf("the downlink can be moved by at most %d kHz from %d Hz", maxFMOffset/1000, t.tp.DownlinkLowHz)}
		}
		t.fmOffset = off
	} else {
		_, t.downSat = t.tp.Tune(hz)
	}
	t.tickLocked()
	return t.copyStatus(), nil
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
	t.tickLocked()
	t.mu.Unlock()
}

func (t *Tracker) publish(s Status) {
	if t.o.OnUpdate != nil {
		t.o.OnUpdate(s)
	}
}

// tickLocked computes the look angles and Doppler and, when the radio is
// due, sends the new frequencies. Caller holds t.mu.
func (t *Tracker) tickLocked() {
	if !t.active() {
		return
	}
	now := t.o.Now()
	defer func() { t.status.Updated = now; t.publish(t.copyStatus()) }()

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
	if !sendDown && !sendUp {
		return
	}
	if t.o.Simulate {
		t.lastDown, t.lastUp, t.lastRR = down, up, rr
		return
	}
	err = t.o.Rig.Do(func(s *rig.Session) error {
		if sendDown {
			if err := s.SetFreq(t.downBand, down); err != nil {
				return fmt.Errorf("downlink %s: %w", t.downBand, err)
			}
		}
		if sendUp {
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
		t.lastUp = up
		t.status.Updates++
	}
}

// followOperator compares what the radio shows with what was last sent. A
// moved downlink means the operator tuned (front panel, web console or
// another client): the passband position follows. A moved uplink means
// another program is steering the radio: the session pauses rather than
// fighting it.
func (t *Tracker) followOperator() {
	if t.o.Simulate || t.lastDown == 0 {
		return
	}
	snap := t.o.Rig.Snapshot()
	if up, ok := snap.Bands[t.upBand.String()]; ok && t.lastUp != 0 && up.FreqHz != 0 && absDiff(up.FreqHz, t.lastUp) > 5 {
		t.pause(fmt.Sprintf("the uplink (%s) was changed to %.6f MHz by someone else; resume to take it back",
			t.upBand, float64(up.FreqHz)/1e6))
		return
	}
	d, ok := snap.Bands[t.downBand.String()]
	if !ok || d.FreqHz == 0 || absDiff(d.FreqHz, t.lastDown) <= 5 {
		return
	}
	// Back out the Doppler that was applied to find the satellite-frame
	// frequency the operator tuned to.
	sat := float64(d.FreqHz) / (1 - t.lastRR/orbit.SpeedOfLight)
	if t.tp.Single() {
		off := int64(math.Round(sat)) - int64(t.tp.DownlinkLowHz)
		t.fmOffset = max(-maxFMOffset, min(maxFMOffset, off))
	} else {
		_, t.downSat = t.tp.Tune(uint64(math.Round(sat)))
	}
	t.lastDown = d.FreqHz // the radio is already there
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
