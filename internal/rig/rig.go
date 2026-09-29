package rig

import (
	"errors"
	"sync"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// Config selects the transport and policy for a Rig. Transport is required;
// Caps may be left zero to use the default IC-910 capability set. PTTPolicy
// defaults to PTTAllow when nil (tests); production should pass PTTBlock until
// the maintainer approves live keying.
type Config struct {
	Transport    transport.Transport
	Caps         Caps
	PTTPolicy    PTTPolicy
	EnableEvents bool // wire the transceive event listener (default true).
}

// state is the authoritative cache — the single source of truth the API and
// rigctld surfaces read. Every successful set updates it, and radio-pushed
// transceive events reconcile it.
type state struct {
	mu sync.RWMutex

	freq   map[VFO]uint64 // Hz, per VFO.
	mode   map[VFO]civ.Mode
	passbd map[VFO]int    // -1 normal (omit), else narrow byte.

	activeVFO VFO
	ptt       bool
	dcd       bool
	split     SplitMode
	trn       bool
	rit       int // Hz.
	xit       int // Hz.
	tsStep    int // Hz (tuning step).
	ant       int // 1 or 2.
	att       int // dB (0 = off).
	power     PowerState

	funcs  map[Func]bool
	levels map[Level]int

	ctcss    float64 // Hz.
	ctcssSQL bool
	dcs      int // DTCS code, 0 = none.
	rptrShift Shift
	rptrOffs  int // Hz.

	memCh     int
	memTable  map[int]MemEntry // tracked memory channels (D4/D10).
	satMode   bool
	satPair   SatellitePair
	bandScope bool
	sweepIntv int    // seconds (3/5/10).
	voxDelay  int    // ms (T16 extended menu).
}

func newState() *state {
	return &state{
		freq:      map[VFO]uint64{},
		mode:      map[VFO]civ.Mode{},
		passbd:    map[VFO]int{},
		activeVFO: VFOMain,
		power:     PwrOn,
		funcs:     map[Func]bool{},
		levels:    map[Level]int{},
		memTable:  map[int]MemEntry{},
	}
}

// Rig is the authoritative IC-910 state engine and the shared Command surface.
type Rig struct {
	caps   Caps
	capsMu sync.RWMutex // guards caps.ModeMapQuirk (D5 runtime toggle).
	wr     *transport.Writer
	tr     transport.Transport // for event wiring (may be FakeRig).
	bus    *Bus
	pttPol PTTPolicy
	st     *state

	events *transport.EventListener
}

// New builds a Rig over the given transport. It performs no I/O beyond what the
// transport already holds.
func New(cfg Config) (*Rig, error) {
	if cfg.Transport == nil {
		return nil, errors.New("rig: Config.Transport is required")
	}
	caps := cfg.Caps
	if caps.Modes == nil {
		caps = IC910Caps()
	}
	pol := cfg.PTTPolicy
	if pol == nil {
		pol = PTTAllow
	}
	r := &Rig{
		caps:   caps,
		wr:     transport.NewWriter(cfg.Transport),
		tr:     cfg.Transport,
		bus:    NewBus(),
		pttPol: pol,
		st:     newState(),
	}
	if cfg.EnableEvents {
		r.events = transport.NewEventListener()
		r.events.Register(r.onTransceiveFrame)
	}
	return r, nil
}

// Caps returns a copy of the capability set.
func (r *Rig) Caps() Caps { return r.caps }

// Bus exposes the event bus for API/WS subscription.
func (r *Rig) Bus() *Bus { return r.bus }

// SetPTTPolicy swaps the PTT gate at runtime (e.g. when the maintainer grants
// or revokes live-keying approval).
func (r *Rig) SetPTTPolicy(p PTTPolicy) {
	if p != nil {
		r.pttPol = p
	}
}

// Events returns the transceive event listener (nil when events are disabled),
// so a test or harness can push unsolicited frames.
func (r *Rig) Events() *transport.EventListener { return r.events }

// Close releases the writer queue and event listener.
func (r *Rig) Close() error {
	if r.events != nil {
		_ = r.events.Close()
	}
	return r.wr.Close()
}

// onTransceiveFrame reconciles an unsolicited radio frame into the cache and
// re-broadcasts it. The IC-910 pushes freq/mode transceive frames; anything
// else is ignored defensively.
func (r *Rig) onTransceiveFrame(frame []byte) {
	cmd, sub, data := parsePushFrame(frame)
	switch cmd {
	case civ.C_SND_FREQ:
		if len(data) >= 5 {
			f := civ.FromBCD(data[:5])
			r.setFreqCache(r.activeVFO(), f)
			r.bus.Publish(StateChanged("freq", r.activeVFO()))
		}
	case civ.C_SND_MODE:
		if sub >= 0 && data != nil {
			m := civ.DecodeMode(byte(sub), r.caps.ModeMapQuirk)
			pb := -1
			if len(data) > 0 {
				pb = int(data[0])
			}
			r.setModeCache(r.activeVFO(), m, pb)
			r.bus.Publish(StateChanged("mode", r.activeVFO()))
		}
	}
}

func (r *Rig) activeVFO() VFO {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.activeVFO
}

// parsePushFrame extracts cmd/sub/data from a CI-V frame
// (FE FE addr ctrl cmd [sub] data FI). It tolerates 1 or 2 preamble bytes.
func parsePushFrame(frame []byte) (cmd byte, sub int, data []byte) {
	// Skip 1 or 2 preamble bytes.
	i := 0
	for i < len(frame) && frame[i] == civ.PR {
		i++
	}
	// Layout after preamble: [addr][ctrl][cmd][sub?][data...][FI]
	if i+4 > len(frame) {
		return 0, -1, nil
	}
	cmd = frame[i+2]
	body := frame[i+3:] // sub? + data... + FI
	if len(body) == 0 || body[len(body)-1] != civ.FI {
		return cmd, -1, nil
	}
	body = body[:len(body)-1] // drop FI
	sub = civ.SNone
	// Only C_SND_MODE carries a sub-command (the mode byte); C_SND_FREQ has
	// none — all trailing bytes are the BCD frequency.
	if cmd == civ.C_SND_MODE && len(body) > 0 {
		sub = int(body[0])
		data = body[1:]
	} else {
		data = body
	}
	return cmd, sub, data
}

// --- cache helpers ---

func (r *Rig) setFreqCache(v VFO, hz uint64) {
	r.st.mu.Lock()
	r.st.freq[v] = hz
	r.st.mu.Unlock()
}

func (r *Rig) setModeCache(v VFO, m civ.Mode, pb int) {
	r.st.mu.Lock()
	r.st.mode[v] = m
	r.st.passbd[v] = pb
	r.st.mu.Unlock()
}

// freqOf returns the cached frequency for vfo (0 if unset).
func (r *Rig) freqOf(v VFO) uint64 {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.freq[v]
}

// modeOf returns the cached mode/passband for vfo.
func (r *Rig) modeOf(v VFO) (civ.Mode, int) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.mode[v], r.st.passbd[v]
}

// modeCached returns the cached mode/passband for vfo plus whether a value is
// present. Unlike modeOf it distinguishes "never set" from a legitimate LSB(0).
func (r *Rig) modeCached(v VFO) (civ.Mode, int, bool) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	m, ok := r.st.mode[v]
	if !ok {
		return 0, -1, false
	}
	return m, r.st.passbd[v], true
}

// --- wire helper ---

// send performs a single serialized Transceive over the writer queue. Reads and
// background polling go on the low-priority lane; state-changing control writes
// (set_freq, set_mode, PTT, RIT/XIT) go high priority so active VFO control is
// never starved by meter polling or readbacks.
func (r *Rig) send(cmd byte, sub int, data []byte, wantData bool) (bool, []byte, error) {
	frame := civ.BuildFrame(r.caps.DefaultAddr, civ.CTRLID, cmd, sub, data)
	if civ.IsReadCommand(cmd) {
		return r.wr.Transceive(frame, wantData)
	}
	return r.wr.TransceiveControl(frame, wantData)
}
