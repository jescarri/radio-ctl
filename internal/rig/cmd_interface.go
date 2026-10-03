package rig

import (
	"math"
	"sort"
	"sync"
	"time"
)

// state is the authoritative cache. Every successful read or write updates it
// and radio-pushed frames reconcile it, so the API can serve a full snapshot
// without touching the bus. Values the IC-910 cannot report over CAT (split,
// repeater shift, memory channel, tuning step, RIT select before first read)
// are only known once set through radio-ctl — Known flags say so.
type state struct {
	mu sync.RWMutex

	cur                      VFO               // current VFO as selected through CAT (VFOCurr = unknown)
	vfos                     map[VFO]*vfoEntry // per-VFO frequency/mode cache
	split                    Split             //
	txVFO                    VFO               // split TX VFO (VFONone until set)
	shift                    map[VFO]Shift     // repeater shift per band (write-only on IC-910)
	levels                   map[string]Value  // level name -> last value
	funcs                    map[string]bool   // func name -> last value
	tones                    map[string]int    // "ctcss"/"ctcss_sql" -> tenths of Hz
	offset                   int               // repeater offset Hz (last read/written)
	ts                       int               // tuning step Hz (write-only on IC-910)
	mem                      int               // memory channel (write-only on IC-910)
	misc                     map[string]int    // rit_select, agc, …
	satmode, scope, ptt, dcd bool
	smeter                   int // raw S-meter
	updated                  time.Time

	// band is the receiver last selected through CAT (VFOMain, VFOSub, or
	// VFOCurr when unknown) and display is what each receiver's display
	// shows, keyed "Main", "Sub" (or "currVFO" while the band is unknown).
	band    VFO
	display map[string]*Display
}

// Display is what one IC-910 receiver shows: the front-panel view the web
// console mirrors. Zero values mean "not known yet" (the IC-910 cannot report
// duplex direction, so Shift stays empty until radio-ctl sets it).
type Display struct {
	FreqHz   uint64  `json:"freq_hz"`
	Mode     string  `json:"mode"`
	WidthHz  int     `json:"width_hz"`
	Narrow   bool    `json:"narrow"`
	Shift    string  `json:"shift,omitempty"` // "None" (simplex), "+", "-"
	OffsetHz int     `json:"offset_hz,omitempty"`
	ToneHz   float64 `json:"tone_hz,omitempty"`
	TSQLHz   float64 `json:"tsql_hz,omitempty"`
	ToneOn   bool    `json:"tone_on"`
	TSQLOn   bool    `json:"tsql_on"`
}

// bandOfVFO returns the receiver a VFO name pins (VFONone for A/B/current).
func bandOfVFO(v VFO) VFO {
	switch v {
	case VFOMain, VFOMainA, VFOMainB:
		return VFOMain
	case VFOSub, VFOSubA, VFOSubB:
		return VFOSub
	}
	return VFONone
}

// keyFor is the display key an operation on eff affects. Caller holds mu.
func (st *state) keyFor(eff VFO) string {
	b := bandOfVFO(eff)
	if b == VFONone {
		b = st.band
	}
	return b.String() // "Main", "Sub" or "currVFO"
}

func (st *state) disp(key string) *Display {
	d := st.display[key]
	if d == nil {
		d = &Display{}
		st.display[key] = d
	}
	return d
}

// displayUpdate applies fn to the display of the receiver eff belongs to and
// returns its key.
func (st *state) displayUpdate(eff VFO, fn func(d *Display)) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	k := st.keyFor(eff)
	fn(st.disp(k))
	st.touch()
	return k
}

func (st *state) key(eff VFO) string {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.keyFor(eff)
}

// swapBands mirrors the IC-910 MAIN/SUB exchange in the cache.
func (st *state) swapBands() {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, m := range []map[string]*Display{st.display} {
		m["Main"], m["Sub"] = m["Sub"], m["Main"]
		for _, k := range []string{"Main", "Sub"} {
			if m[k] == nil {
				delete(m, k)
			}
		}
	}
	st.vfos[VFOMain], st.vfos[VFOSub] = st.vfos[VFOSub], st.vfos[VFOMain]
	for _, v := range []VFO{VFOMain, VFOSub} {
		if st.vfos[v] == nil {
			delete(st.vfos, v)
		}
	}
	st.touch()
}

type vfoEntry struct {
	Freq  uint64
	Mode  Mode
	Width int
}

func newState() state {
	return state{
		cur:     VFOCurr,
		vfos:    map[VFO]*vfoEntry{},
		shift:   map[VFO]Shift{},
		levels:  map[string]Value{},
		funcs:   map[string]bool{},
		tones:   map[string]int{},
		misc:    map[string]int{},
		mem:     -1,
		ts:      -1,
		band:    VFOCurr,
		display: map[string]*Display{},
	}
}

func (st *state) touch() { st.updated = time.Now() }

func (st *state) currentVFO() VFO {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cur
}

func (st *state) setCurrent(v VFO) {
	st.mu.Lock()
	if st.cur == VFOCurr && v != VFOCurr {
		// Values read before any VFO was selected belong to an unknown VFO;
		// drop them rather than show a phantom receiver.
		delete(st.vfos, VFOCurr)
	}
	if b := bandOfVFO(v); b != VFONone {
		if st.band == VFOCurr {
			delete(st.display, "currVFO")
		}
		st.band = b
	}
	st.cur = v
	st.touch()
	st.mu.Unlock()
}

func (st *state) entry(v VFO) *vfoEntry {
	e := st.vfos[v]
	if e == nil {
		e = &vfoEntry{Mode: ModeNone}
		st.vfos[v] = e
	}
	return e
}

// receiverFor picks the receiver a transceive frequency belongs to. The
// broadcast does not say which receiver's dial moved; it is filed under the
// selected one unless that receiver is on another band and the other one is
// on this frequency's band (MAIN and SUB are always on different bands on the
// IC-910, so the band identifies the receiver).
func (st *state) receiverFor(v VFO, hz uint64) VFO {
	st.mu.RLock()
	defer st.mu.RUnlock()
	cur := bandOfVFO(v)
	if cur == VFONone {
		cur = st.band
	}
	if cur != VFOMain && cur != VFOSub {
		return v
	}
	other := VFOMain
	if cur == VFOMain {
		other = VFOSub
	}
	same := func(key string) bool {
		d := st.display[key]
		return d != nil && d.FreqHz != 0 && d.FreqHz/100_000_000 == hz/100_000_000
	}
	if !same(cur.String()) && same(other.String()) {
		return other
	}
	return v
}

func (st *state) setFreq(v VFO, hz uint64) {
	st.mu.Lock()
	st.entry(v).Freq = hz
	st.disp(st.keyFor(v)).FreqHz = hz
	st.touch()
	st.mu.Unlock()
}

func (st *state) setMode(v VFO, m Mode, w int) {
	st.mu.Lock()
	e := st.entry(v)
	e.Mode, e.Width = m, w
	d := st.disp(st.keyFor(v))
	d.Mode, d.WidthHz = ModeName(m), w
	d.Narrow = w > 0 && w < PassbandNormalFor(m)
	st.touch()
	st.mu.Unlock()
}

func (st *state) cached(v VFO) (vfoEntry, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	e, ok := st.vfos[v]
	if !ok {
		return vfoEntry{Mode: ModeNone}, false
	}
	return *e, true
}

func (st *state) update(fn func(st *state)) {
	st.mu.Lock()
	fn(st)
	st.touch()
	st.mu.Unlock()
}

// State is a point-in-time snapshot of the cache for the API and WebSocket.
type State struct {
	CurrentVFO string              `json:"current_vfo"`
	Band       string              `json:"band"`  // selected receiver: Main, Sub (currVFO = unknown)
	Bands      map[string]Display  `json:"bands"` // what each receiver's display shows
	VFOs       map[string]VFOState `json:"vfos"`
	Split      bool                `json:"split"`
	TxVFO      string              `json:"tx_vfo"`
	SatMode    bool                `json:"sat_mode"`
	BandScope  bool                `json:"bandscope"`
	PTT        bool                `json:"ptt"`
	DCD        bool                `json:"squelch_open"`
	SMeterRaw  int                 `json:"smeter_raw"`
	SMeterDB   int                 `json:"smeter_db"`
	Levels     map[string]float64  `json:"levels"`
	Funcs      map[string]bool     `json:"funcs"`
	CTCSSHz    float64             `json:"ctcss_hz,omitempty"`
	TSQLHz     float64             `json:"ctcss_sql_hz,omitempty"`
	RptrShift  map[string]string   `json:"rptr_shift,omitempty"`
	RptrOffset int                 `json:"rptr_offset_hz"`
	TuningStep int                 `json:"tuning_step_hz,omitempty"`
	MemChannel int                 `json:"mem_channel,omitempty"`
	RITSelect  *int                `json:"rit_select,omitempty"`
	AGC        *int                `json:"agc,omitempty"`
	Transmit   bool                `json:"transmit_enabled"`
	Updated    time.Time           `json:"updated"`
}

// VFOState is one VFO in the snapshot.
type VFOState struct {
	FreqHz  uint64 `json:"freq_hz"`
	Mode    string `json:"mode"`
	WidthHz int    `json:"width_hz"`
}

// Snapshot returns the cached state without touching the radio.
func (r *Rig) Snapshot() State {
	st := &r.st
	st.mu.RLock()
	defer st.mu.RUnlock()
	out := State{
		CurrentVFO: st.cur.String(),
		Band:       st.band.String(),
		Bands:      map[string]Display{},
		VFOs:       map[string]VFOState{},
		Split:      st.split == SplitOn,
		TxVFO:      st.txVFO.String(),
		SatMode:    st.satmode,
		BandScope:  st.scope,
		PTT:        st.ptt,
		DCD:        st.dcd,
		SMeterRaw:  st.smeter,
		SMeterDB:   rawToStrength(st.smeter),
		Levels:     map[string]float64{},
		Funcs:      map[string]bool{},
		RptrOffset: st.offset,
		Transmit:   r.allowTX,
		Updated:    st.updated,
	}
	keys := make([]VFO, 0, len(st.vfos))
	for v := range st.vfos {
		keys = append(keys, v)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, v := range keys {
		e := st.vfos[v]
		out.VFOs[v.String()] = VFOState{FreqHz: e.Freq, Mode: ModeName(e.Mode), WidthHz: e.Width}
	}
	for k, d := range st.display {
		out.Bands[k] = *d
	}
	for k, v := range st.levels {
		if levelIsFloat(k) {
			out.Levels[k] = math.Round(float64(v.F)*1e6) / 1e6
		} else {
			out.Levels[k] = float64(v.I)
		}
	}
	for k, v := range st.funcs {
		out.Funcs[k] = v
	}
	if t, ok := st.tones["ctcss"]; ok {
		out.CTCSSHz = float64(t) / 10
	}
	if t, ok := st.tones["ctcss_sql"]; ok {
		out.TSQLHz = float64(t) / 10
	}
	if len(st.shift) > 0 {
		out.RptrShift = map[string]string{}
		for v, s := range st.shift {
			out.RptrShift[v.String()] = s.String()
		}
	}
	if st.ts > 0 {
		out.TuningStep = st.ts
	}
	if st.mem > 0 {
		out.MemChannel = st.mem
	}
	if v, ok := st.misc["rit_select"]; ok {
		out.RITSelect = &v
	}
	if v, ok := st.misc["agc"]; ok {
		out.AGC = &v
	}
	return out
}
