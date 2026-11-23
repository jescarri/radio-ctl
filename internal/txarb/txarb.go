// Package txarb is the TX arbiter (ADR-0002 §3, shared with ADR-0001): the
// single authority that decides who may key the IC-910's one transmitter and
// its one DATA IN pin. At most one lease is active at a time, owned by a
// browser voice session ("voice:<id>") or the TNC ("tnc").
//
// Ordering is fixed:
//
//	key:   grant lease → CI-V PTT on (wait for the ACK) → open the audio gate
//	unkey: [data: play out queued audio] → close the gate → drain the device
//	       buffer → CI-V PTT off → read PTT back to reconcile
//
// Safety:
//   - a lease needs --allow-transmit, the operator's TX switch in the UI, a
//     station callsign, a TX audio device, and (TNC) TNC mode enabled;
//   - voice keying is momentary: the browser heartbeats every 100 ms and
//     the lease is released after Heartbeat (500 ms) without one;
//   - a time-out timer (voice 180 s, data 30 s) forces the radio off;
//   - while a lease is active, every other PTT path (rigctld :4532, REST,
//     raw CI-V) is refused through rig.SetPTTInterlock.
//
// Tests use FakeRig only. Nothing here is ever exercised against the live
// radio by automated sessions.
package txarb

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Kind is the lease type.
type Kind string

const (
	Voice Kind = "voice"
	TNC   Kind = "tnc"
)

// OwnerTNC is the TNC's lease owner.
const OwnerTNC = "tnc"

// Config configures an Arbiter.
type Config struct {
	Rig *rig.Rig
	// Player is the TX audio path; nil means no TX audio device, and every
	// lease is refused.
	Player *audio.Player
	// Callsign returns the station callsign ("" = not configured: refused).
	Callsign func() string
	// TXWindow, when set, must approve the current transmit frequency.
	TXWindow func() (ok bool, why string)

	VoiceTOT  time.Duration // default 180 s
	DataTOT   time.Duration // default 30 s
	Heartbeat time.Duration // voice dead-man, default 500 ms
	// DataDrain bounds how long queued TNC audio may play out after the TNC
	// asks to unkey (default 10 s; the data TOT still applies).
	DataDrain time.Duration
	// KeyUpDelay is the pause between the radio's PTT ACK and opening the
	// audio gate, for the transmitter's TX/RX switch-over (default 30 ms).
	// The audio waits in its queue meanwhile, so nothing is cut: Direwolf's
	// TXDELAY flags and the start of speech are delayed, not lost.
	KeyUpDelay time.Duration
	// TailHold keeps PTT on this long after the last sample reached the DAC
	// (default 20 ms), so the transmitter never drops before the tail.
	TailHold time.Duration
	// OnRelease is called (without locks) after a lease ended and the radio
	// was unkeyed; reason is "released" for a normal end.
	OnRelease func(owner string, kind Kind, reason string)

	Log *slog.Logger
}

func (c Config) withDefaults() Config {
	if c.VoiceTOT <= 0 {
		c.VoiceTOT = 180 * time.Second
	}
	if c.DataTOT <= 0 {
		c.DataTOT = 30 * time.Second
	}
	if c.Heartbeat <= 0 {
		c.Heartbeat = 500 * time.Millisecond
	}
	if c.KeyUpDelay <= 0 {
		c.KeyUpDelay = 30 * time.Millisecond
	}
	if c.TailHold <= 0 {
		c.TailHold = 20 * time.Millisecond
	}
	if c.DataDrain <= 0 {
		c.DataDrain = 10 * time.Second
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Callsign == nil {
		c.Callsign = func() string { return "" }
	}
	return c
}

// LeaseInfo describes the active lease.
type LeaseInfo struct {
	Owner   string    `json:"owner"`
	Kind    Kind      `json:"kind"`
	Since   time.Time `json:"since"`
	Expires time.Time `json:"expires"` // time-out timer
}

// Status is the arbiter state for the API.
type Status struct {
	AllowTransmit bool       `json:"allow_transmit"` // daemon --allow-transmit
	Enabled       bool       `json:"enabled"`        // operator TX switch
	TNCEnabled    bool       `json:"tnc_enabled"`
	Callsign      string     `json:"callsign,omitempty"`
	TXAudio       bool       `json:"tx_audio"`
	Lease         *LeaseInfo `json:"lease,omitempty"`
	Ready         bool       `json:"ready"`             // a voice lease would be granted now
	Blocked       string     `json:"blocked,omitempty"` // why not
	LastDenial    string     `json:"last_denial,omitempty"`
	VoiceTOT      float64    `json:"voice_tot_s"`
	DataTOT       float64    `json:"data_tot_s"`
}

type lease struct {
	LeaseInfo
	src       audio.TXSource
	tot       *time.Timer
	deadman   *time.Timer
	releasing bool
	// pending: the owner asked to unkey once its queued audio has played
	// (ReleaseWhenDrained); gen identifies that request.
	pending bool
	gen     int
}

// Arbiter is the TX authority. Lock order: the rig operation lock, then mu.
type Arbiter struct {
	cfg Config
	log *slog.Logger

	mu         sync.Mutex
	enabled    bool
	tncEnabled bool
	cur        *lease
	lastDenial string

	owner atomic.Pointer[string] // lease owner, for the interlock (no mu)
	self  atomic.Bool            // the arbiter itself is calling SetPTT
}

// New builds an Arbiter and installs its PTT interlock on cfg.Rig.
func New(cfg Config) *Arbiter {
	cfg = cfg.withDefaults()
	a := &Arbiter{cfg: cfg, log: cfg.Log}
	cfg.Rig.SetPTTInterlock(a.interlock)
	return a
}

// Close removes the interlock and releases any lease.
func (a *Arbiter) Close() {
	a.ReleaseAll("shutdown")
	a.cfg.Rig.SetPTTInterlock(nil)
}

// DeniedError is a refused lease. Its Hamlib code is ENAVAIL (RPRT -11 on
// the TNC's rigctld listener).
type DeniedError struct{ Reason string }

func (e *DeniedError) Error() string { return "transmit refused: " + e.Reason }

// RigError converts err for the rigctld surface.
func RigError(err error) error {
	var d *DeniedError
	if errors.As(err, &d) {
		return &rig.Error{Code: rig.ENAVAIL, Op: "set_ptt", Msg: d.Reason}
	}
	return err
}

// interlock refuses PTT from every other path while a lease is active.
func (a *Arbiter) interlock(on bool) error {
	if a.self.Load() || !on {
		return nil
	}
	if o := a.owner.Load(); o != nil {
		return &rig.Error{Code: rig.ERJCTED, Op: "set_ptt", Msg: "the transmitter is in use by " + *o + " (TX arbiter)"}
	}
	return nil
}

// SetEnabled is the operator's TX switch (UI). Turning it off releases any
// active lease.
func (a *Arbiter) SetEnabled(on bool) {
	a.mu.Lock()
	a.enabled = on
	a.mu.Unlock()
	a.log.Info("tx: operator switch", "enabled", on)
	if !on {
		a.ReleaseAll("operator disabled TX")
	}
}

// SetTNCEnabled marks TNC mode on or off (ADR-0001: the supervisor sets it
// when Direwolf runs). Off releases a TNC lease.
func (a *Arbiter) SetTNCEnabled(on bool) {
	a.mu.Lock()
	a.tncEnabled = on
	held := a.cur != nil && a.cur.Kind == TNC
	a.mu.Unlock()
	if !on && held {
		_ = a.Unkey(OwnerTNC)
	}
}

// Status reports the arbiter.
func (a *Arbiter) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := Status{
		AllowTransmit: a.cfg.Rig.TransmitAllowed(), Enabled: a.enabled, TNCEnabled: a.tncEnabled,
		Callsign: a.cfg.Callsign(), TXAudio: a.cfg.Player != nil, LastDenial: a.lastDenial,
		VoiceTOT: a.cfg.VoiceTOT.Seconds(), DataTOT: a.cfg.DataTOT.Seconds(),
	}
	if a.cur != nil {
		li := a.cur.LeaseInfo
		s.Lease = &li
	}
	s.Blocked = a.blockedLocked(Voice)
	s.Ready = s.Blocked == ""
	return s
}

// blockedLocked returns why a new lease of kind would be refused ("" = ok).
func (a *Arbiter) blockedLocked(kind Kind) string {
	switch {
	case !a.cfg.Rig.TransmitAllowed():
		return "transmit is disabled on this daemon (--allow-transmit)"
	case !a.enabled:
		return "TX is switched off in the console"
	case a.cfg.Callsign() == "":
		return "no station callsign configured"
	case a.cfg.Player == nil:
		return "no TX audio device (--audio-playback)"
	case !a.cfg.Player.Status().Running:
		// Keying with no device would send a blank carrier, and queued TNC
		// audio would never drain, so the frame-end unkey never comes.
		return "the TX audio device is not available (" + a.cfg.Player.Status().Error + ")"
	case kind == TNC && !a.tncEnabled:
		return "TNC mode is off"
	}
	if a.cfg.TXWindow != nil {
		if ok, why := a.cfg.TXWindow(); !ok {
			return why
		}
	}
	return ""
}

func (a *Arbiter) publish(owner string, on bool, text string) {
	a.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventTX, Name: owner, On: &on, Text: text, Source: "arbiter"})
}

func (a *Arbiter) deny(owner, why string) error {
	a.lastDenial = owner + ": " + why
	a.log.Warn("tx: denied", "owner", owner, "reason", why)
	a.publish(owner, false, "denied: "+why)
	return &DeniedError{Reason: why}
}

// Key grants owner a lease of kind with src as the audio, keys the radio and
// opens the audio gate. Keying again with the same owner refreshes the
// heartbeat.
func (a *Arbiter) Key(owner string, kind Kind, src audio.TXSource) error {
	return a.cfg.Rig.Do(func(s *rig.Session) error { return a.KeyIn(s, owner, kind, src) })
}

// KeyIn is Key inside an operation the caller already holds (the TNC's
// rigctld listener, whose command handlers run with the lock held).
func (a *Arbiter) KeyIn(s *rig.Session, owner string, kind Kind, src audio.TXSource) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.cur; c != nil {
		if c.Owner == owner && !c.releasing {
			// Keying again while a drained release is pending keeps the
			// transmitter up (back-to-back frames).
			c.pending = false
			a.touchLocked(c)
			return nil
		}
		return a.deny(owner, "the transmitter is in use by "+c.Owner)
	}
	if why := a.blockedLocked(kind); why != "" {
		return a.deny(owner, why)
	}
	if a.cfg.Rig.PTTCached() {
		return a.deny(owner, "the radio is already transmitting (keyed by another client)")
	}
	now := time.Now()
	tot := a.cfg.VoiceTOT
	if kind == TNC {
		tot = a.cfg.DataTOT
	}
	l := &lease{LeaseInfo: LeaseInfo{Owner: owner, Kind: kind, Since: now, Expires: now.Add(tot)}, src: src}
	a.cur = l
	a.owner.Store(&owner)

	a.self.Store(true)
	err := s.SetPTT(true)
	a.self.Store(false)
	if err != nil {
		a.cur = nil
		a.owner.Store(nil)
		// The radio may have keyed without its ACK reaching us; make sure.
		a.forceOffLocked(s)
		return a.deny(owner, "PTT on failed: "+err.Error())
	}
	// The radio has ACKed PTT on; give the transmitter its switch-over time
	// before audio flows (it stays queued in src meanwhile).
	time.Sleep(a.cfg.KeyUpDelay)
	a.cfg.Player.SetSource(src)
	l.tot = time.AfterFunc(tot, func() { a.expire(l, "time-out timer") })
	if kind == Voice {
		l.deadman = time.AfterFunc(a.cfg.Heartbeat, func() { a.expire(l, "PTT heartbeat lost") })
	}
	a.log.Info("tx: granted", "owner", owner, "kind", kind, "tot", tot)
	a.publish(owner, true, "granted")
	return nil
}

func (a *Arbiter) touchLocked(l *lease) {
	if l.deadman != nil {
		l.deadman.Reset(a.cfg.Heartbeat)
	}
}

// Heartbeat keeps owner's voice lease alive; false when owner holds none.
func (a *Arbiter) Heartbeat(owner string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur == nil || a.cur.Owner != owner || a.cur.releasing {
		return false
	}
	a.touchLocked(a.cur)
	return true
}

// Holds reports whether owner holds the lease.
func (a *Arbiter) Holds(owner string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cur != nil && a.cur.Owner == owner
}

// Unkey releases owner's lease (no-op when it holds none).
func (a *Arbiter) Unkey(owner string) error {
	return a.cfg.Rig.Do(func(s *rig.Session) error { return a.UnkeyIn(s, owner) })
}

// UnkeyIn is Unkey inside an operation the caller already holds.
func (a *Arbiter) UnkeyIn(s *rig.Session, owner string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur == nil || a.cur.Owner != owner {
		return nil
	}
	return a.releaseLocked(s, a.cur, "released")
}

// ReleaseWhenDrained unkeys owner once its source has played out its queued
// audio, without holding any lock while it waits (Direwolf's T 0 arrives as
// soon as it has written a burst). Keying again before then cancels it.
func (a *Arbiter) ReleaseWhenDrained(owner string) {
	a.mu.Lock()
	l := a.cur
	if l == nil || l.Owner != owner || l.releasing {
		a.mu.Unlock()
		return
	}
	l.pending = true
	l.gen++
	gen := l.gen
	a.mu.Unlock()
	go func() {
		deadline := time.Now().Add(a.cfg.DataDrain)
		for l.src.Pending() > 0 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
			a.mu.Lock()
			still := a.cur == l && l.pending && l.gen == gen
			a.mu.Unlock()
			if !still {
				return
			}
		}
		_ = a.cfg.Rig.Do(func(s *rig.Session) error {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.cur != l || !l.pending || l.gen != gen {
				return nil
			}
			return a.releaseLocked(s, l, "released")
		})
	}()
}

// Blocked says why a new lease of kind would be refused now ("" = it would
// be granted, unless the transmitter is busy).
func (a *Arbiter) Blocked(kind Kind) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.blockedLocked(kind)
}

// ReleaseAll drops any lease (operator switch off, shutdown).
func (a *Arbiter) ReleaseAll(reason string) {
	_ = a.cfg.Rig.Do(func(s *rig.Session) error {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.cur != nil {
			return a.releaseLocked(s, a.cur, reason)
		}
		return nil
	})
}

// expire is a timer firing (TOT or dead-man).
func (a *Arbiter) expire(l *lease, reason string) {
	_ = a.cfg.Rig.Do(func(s *rig.Session) error {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.cur != l {
			return nil // already released
		}
		a.log.Warn("tx: forced release", "owner", l.Owner, "reason", reason)
		return a.releaseLocked(s, l, reason)
	})
}

// releaseLocked runs the unkey sequence. Holds the rig lock and mu.
func (a *Arbiter) releaseLocked(s *rig.Session, l *lease, reason string) error {
	l.releasing = true
	if l.tot != nil {
		l.tot.Stop()
	}
	if l.deadman != nil {
		l.deadman.Stop()
	}
	// Voice: the operator let go, cut now. Data: Direwolf's frame tail is
	// still queued (its TXTAIL is timed against the loopback, not the
	// radio), so play it out before the gate closes.
	drain := l.Kind == TNC && reason == "released"
	if err := a.cfg.Player.Release(drain, a.cfg.DataDrain); err != nil {
		a.log.Warn("tx: drain", "owner", l.Owner, "err", err)
	}
	if reason == "released" {
		time.Sleep(a.cfg.TailHold) // forced releases (TOT, dead-man) cut at once
	}
	err := a.forceOffLocked(s)
	a.cur = nil
	a.owner.Store(nil)
	a.log.Info("tx: released", "owner", l.Owner, "reason", reason, "keyed_for", time.Since(l.Since).Round(time.Millisecond))
	a.publish(l.Owner, false, reason)
	if a.cfg.OnRelease != nil {
		go a.cfg.OnRelease(l.Owner, l.Kind, reason)
	}
	return err
}

// forceOffLocked sends PTT off and reads it back, retrying once.
func (a *Arbiter) forceOffLocked(s *rig.Session) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		a.self.Store(true)
		err = s.SetPTT(false)
		a.self.Store(false)
		if err == nil {
			on, gerr := s.GetPTT()
			if gerr == nil && !on {
				return nil
			}
			if gerr == nil {
				err = fmt.Errorf("radio still reports PTT on")
			} else {
				err = gerr
			}
		}
		a.log.Error("tx: PTT off not confirmed, retrying", "attempt", attempt+1, "err", err)
		time.Sleep(50 * time.Millisecond)
	}
	a.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventTX, Text: "PTT OFF NOT CONFIRMED: " + err.Error(), Source: "arbiter"})
	return err
}
