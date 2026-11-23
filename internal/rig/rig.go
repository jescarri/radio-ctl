// Package rig is the IC-910(H) model and authoritative state engine. It turns
// Hamlib-level operations (set_freq on a VFO, get_level STRENGTH, …) into the
// exact CI-V frame sequences Hamlib's icom backend sends, keeps a cache of the
// radio state, reconciles radio-pushed transceive frames into that cache, and
// publishes change events for the WebSocket API.
//
// Both network surfaces — the rigctld wire protocol (internal/rigctld) and the
// HTTP/WebSocket API (internal/api) — drive one *Rig. Every public operation
// takes the rig's operation lock for its whole CI-V sequence, which is the
// daemon-wide serialization upstream rigctld gets from its global mutex: a
// "select VFO, set frequency, restore VFO" sequence can never interleave with
// another client's command.
package rig

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// Config configures a Rig.
type Config struct {
	// Transport is the CI-V link (a *transport.Serial or a FakeRig link).
	Transport transport.Transport
	// Addr is the radio's CI-V address; 0 selects 0x60.
	Addr byte
	// ModeQuirk enables the firmware FM/RTTY swap some IC-910 units have
	// (Hamlib HAVE_WEIRD_IC910_MODES).
	ModeQuirk bool
	// AllowTransmit enables PTT keying and CW. It is false by default; the
	// transport's NoTransmitGuard is an independent second interlock.
	AllowTransmit bool
	// PTTKeyer, when set, keys the transmitter through a hardware line (the
	// RTS ∧ ¬DTR gate on DATA MAIN pin 3) instead of CI-V 1C 00 01. Every
	// change is confirmed by reading CI-V 1C 00 back (see ptt.go).
	PTTKeyer PTTKeyer
	// PTTConfirm is how long SetPTT waits for the radio to report the new
	// PTT state after a hardware key or unkey; 0 selects 250 ms.
	PTTConfirm time.Duration
	// Logger receives debug/diagnostic output; nil discards it.
	Logger *slog.Logger
}

// Rig is the IC-910 state engine.
type Rig struct {
	tr        transport.Transport
	addr      byte
	quirk     bool
	allowTX   bool
	keyer     PTTKeyer
	confirm   time.Duration
	log       *slog.Logger
	bus       *Bus
	opMu      sync.Mutex // serializes whole operations (see package doc)
	st        state
	startedAt time.Time
	pttGate   atomic.Pointer[PTTInterlock]
}

// New builds a Rig over cfg.Transport and subscribes to radio-pushed frames.
// It performs no I/O.
func New(cfg Config) (*Rig, error) {
	if cfg.Transport == nil {
		return nil, errf(ECONF, "new", "Config.Transport is required")
	}
	addr := cfg.Addr
	if addr == 0 {
		addr = transport.DefaultAddr
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	r := &Rig{
		tr:        cfg.Transport,
		addr:      addr,
		quirk:     cfg.ModeQuirk,
		allowTX:   cfg.AllowTransmit,
		keyer:     cfg.PTTKeyer,
		confirm:   cfg.PTTConfirm,
		log:       log,
		bus:       NewBus(),
		st:        newState(),
		startedAt: time.Now(),
	}
	if r.confirm <= 0 {
		r.confirm = 250 * time.Millisecond
	}
	cfg.Transport.SetAsyncHandler(r.onAsync)
	return r, nil
}

// Bus exposes the event bus for API/WS subscription.
func (r *Rig) Bus() *Bus { return r.bus }

// TransmitAllowed reports whether PTT/CW are enabled.
func (r *Rig) TransmitAllowed() bool { return r.allowTX }

// Close releases the transport.
func (r *Rig) Close() error { return r.tr.Close() }

// Session is a held operation lock. Every radio operation is a method on
// Session, so a caller can make several of them atomic with respect to all
// other clients (rigctld's per-command critical section, a preset that sets
// ten things, a Doppler-tracking VFO swap).
type Session struct {
	r *Rig
	// hamlibVFO applies Hamlib's vfo_fixup to every VFO argument, as rigctld
	// does: on the IC-910 "Main"/"Sub" mean VFO A/B unless satellite mode is
	// on. API sessions leave it off so Main/Sub always address the bands.
	hamlibVFO bool
}

// Do runs fn with the operation lock held.
func (r *Rig) Do(fn func(s *Session) error) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return fn(&Session{r: r})
}

// DoHamlib is Do with Hamlib VFO semantics (for the rigctld surface).
func (r *Rig) DoHamlib(fn func(s *Session) error) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return fn(&Session{r: r, hamlibVFO: true})
}

// TryDo runs fn only if no other operation is in progress and reports whether
// it ran. The meter poller uses it so background reads never delay control
// traffic from Gpredict-style clients.
func (r *Rig) TryDo(fn func(s *Session) error) (bool, error) {
	if !r.opMu.TryLock() {
		return false, nil
	}
	defer r.opMu.Unlock()
	return true, fn(&Session{r: r})
}

// --- wire helpers ---------------------------------------------------------

// xfer sends one command and returns the reply payload after the command
// byte. A NAK becomes ERJCTED (Hamlib icom_one_transaction).
func (s *Session) xfer(op string, cmd byte, sub int, data []byte) ([]byte, error) {
	frame := civ.BuildFrame(s.r.addr, civ.CTRLID, cmd, sub, data)
	rep, err := s.r.tr.Transceive(frame)
	if err != nil {
		return nil, wireErr(op, err)
	}
	if !rep.ACK {
		return nil, &Error{Code: ERJCTED, Op: op, Msg: "radio NAK"}
	}
	return rep.Payload, nil
}

// set sends a command that expects a bare ACK.
func (s *Session) set(op string, cmd byte, sub int, data []byte) error {
	p, err := s.xfer(op, cmd, sub, data)
	if err != nil {
		return err
	}
	if len(p) != 0 {
		return &Error{Code: EPROTO, Op: op, Msg: "unexpected data reply"}
	}
	return nil
}

// query sends a read command and returns the data after the echoed
// sub-command (or after the command byte when sub is SNone), requiring at
// least min bytes.
func (s *Session) query(op string, cmd byte, sub int, min int) ([]byte, error) {
	p, err := s.xfer(op, cmd, sub, nil)
	if err != nil {
		return nil, err
	}
	if sub != civ.SNone {
		if len(p) == 0 {
			return nil, &Error{Code: EPROTO, Op: op, Msg: "short reply"}
		}
		p = p[1:]
	}
	if len(p) < min {
		return nil, &Error{Code: EPROTO, Op: op, Msg: "short reply"}
	}
	return p, nil
}

// --- radio-pushed frames --------------------------------------------------

// onAsync reconciles a transceive broadcast (the operator turned the dial or
// changed mode on the front panel) into the cache and publishes it. It runs
// on the transport reader goroutine and never touches the wire.
func (r *Rig) onAsync(frame []byte) {
	h, payload, ok := civ.SplitFrame(frame)
	if !ok {
		return
	}
	v := r.st.currentVFO()
	key := r.st.key(v)
	switch h.Cmd {
	case civ.C_SND_FREQ, civ.C_RD_FREQ:
		if len(payload) >= 5 {
			hz := civ.FromBCD(payload[:5])
			if o := r.st.receiverFor(v, hz); o != v {
				v, key = o, r.st.key(o)
			}
			r.st.setFreq(v, hz)
			r.bus.Publish(Event{Kind: EventFreq, VFO: key, Hz: hz, Source: "radio"})
		}
	case civ.C_SND_MODE, civ.C_RD_MODE:
		if len(payload) >= 1 {
			m := civ.DecodeMode(payload[0], r.quirk)
			filter := byte(0)
			if len(payload) > 1 {
				filter = payload[1]
			}
			w := widthForFilter(m, filter)
			r.st.setMode(v, m, w)
			r.bus.Publish(Event{Kind: EventMode, VFO: key, Mode: ModeName(m), Width: w, Source: "radio"})
		}
	}
}
