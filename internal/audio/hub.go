package audio

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Squelch sources (hardware doc §4).
const (
	// SquelchFTDI: DATA pin 6 of each socket through an NPN buffer to the
	// CI-V cable's FT232R (MAIN → CTS, SUB → DSR); fed by SetSquelch.
	SquelchFTDI = "ftdi"
	// SquelchSoftware: hiss detector on the captured audio (FM only).
	SquelchSoftware = "software"
	// SquelchOff: no squelch; the gates are always open.
	SquelchOff = "off"
)

// ParseSquelch validates a squelch source name. "hardware" is accepted as
// an alias of SquelchFTDI (the radio's own per-band squelch lines).
func ParseSquelch(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case SquelchFTDI, "hardware", "hw":
		return SquelchFTDI, nil
	case SquelchSoftware, "sw":
		return SquelchSoftware, nil
	case SquelchOff:
		return SquelchOff, nil
	}
	return "", fmt.Errorf("unknown squelch source %q (hardware, software or off)", s)
}

// Gate overrides, per band.
const (
	GateAuto = "auto" // follow squelch (bypassed in satellite mode)
	GateOpen = "open" // "gate off" in the UI: always pass audio
)

// RadioContext is what the gates need from the radio, polled from the rig
// cache (never the wire).
type RadioContext struct {
	// SatMode is true when the radio is in satellite mode (CI-V 1A 07) or a
	// tracker session is active: the gates are bypassed so weak downlinks are
	// never chopped.
	SatMode bool
	// Mode is each band's operating mode (FM, USB, ...). The software
	// squelch only works on FM; other modes leave the gate open.
	Mode [2]string
}

// Config configures a Hub.
type Config struct {
	// OpenCapture opens the receive device; it is called again after a
	// device error (USB unplug, xrun), with back-off.
	OpenCapture func() (Source, error)
	// OpenPlayback opens the TX device; nil runs receive-only (the TX
	// arbiter then refuses audio transmissions).
	OpenPlayback func() (Sink, error)
	// CaptureName and PlaybackName are reported in Status.
	CaptureName, PlaybackName, Backend string

	// Squelch selects the squelch source (SquelchFTDI, SquelchSoftware,
	// SquelchOff; default software).
	Squelch     string
	SoftSquelch SoftSquelchConfig
	// Radio returns the radio context; polled every 250 ms. Nil = FM, no
	// satellite mode.
	Radio func() RadioContext

	// OnSquelch is called (from the capture goroutine; must not block) when
	// a band's squelch opens or closes. The daemon publishes it on the bus.
	OnSquelch func(b Band, open bool, source string)
	// OnStatus is called about 10 times a second with the meters and gates
	// (the daemon broadcasts it on the WebSocket). Must not block.
	OnStatus func(Status)

	Log *slog.Logger
}

// BandStatus is one receiver in Status.
type BandStatus struct {
	Band     string  `json:"band"`
	Squelch  bool    `json:"squelch_open"` // raw squelch (signal present)
	Gate     bool    `json:"gate_open"`    // what the browser hears
	Override string  `json:"override"`
	Level    Level   `json:"level"`
	HissDBFS float64 `json:"hiss_dbfs,omitempty"` // software squelch measurement
	Mode     string  `json:"mode,omitempty"`
}

// TapStatus reports a consumer.
type TapStatus struct {
	Name    string `json:"name"`
	Dropped uint64 `json:"dropped"`
}

// Status is the hub's state for the API and the WebSocket.
type Status struct {
	Running   bool          `json:"running"`
	Error     string        `json:"error,omitempty"`
	Backend   string        `json:"backend"`
	Capture   string        `json:"capture"`
	Playback  string        `json:"playback,omitempty"`
	CanTX     bool          `json:"tx_audio"`
	Squelch   string        `json:"squelch_source"`
	SatMode   bool          `json:"sat_mode"`
	Bands     [2]BandStatus `json:"bands"`
	TX        TXStatus      `json:"tx"`
	Blocks    uint64        `json:"blocks"`
	Restarts  uint64        `json:"restarts"`
	Taps      []TapStatus   `json:"taps,omitempty"`
	UpdatedAt time.Time     `json:"updated"`
}

// Hub is the audio hub. Create with New, start with Run.
type Hub struct {
	cfg Config
	log *slog.Logger

	player *Player

	mu        sync.Mutex
	taps      map[*Tap]struct{}
	override  [2]string
	hwSquelch [2]bool
	status    Status

	radio    atomic.Pointer[RadioContext]
	blocks   atomic.Uint64
	restarts atomic.Uint64
	onStatus atomic.Pointer[func(Status)]
}

// SetOnStatus replaces Config.OnStatus (the API registers itself after the
// hub is built).
func (h *Hub) SetOnStatus(fn func(Status)) { h.onStatus.Store(&fn) }

// New builds a Hub; nothing is opened until Run.
func New(cfg Config) *Hub {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if sq, err := ParseSquelch(cfg.Squelch); err == nil {
		cfg.Squelch = sq
	} else {
		cfg.Squelch = SquelchSoftware
	}
	h := &Hub{cfg: cfg, log: cfg.Log, taps: map[*Tap]struct{}{}, override: [2]string{GateAuto, GateAuto}}
	h.radio.Store(&RadioContext{Mode: [2]string{"FM", "FM"}})
	if cfg.OpenPlayback != nil {
		h.player = newPlayer(cfg.OpenPlayback, cfg.Log)
	}
	if cfg.OnStatus != nil {
		h.SetOnStatus(cfg.OnStatus)
	}
	h.status = Status{Backend: cfg.Backend, Capture: cfg.CaptureName, Playback: cfg.PlaybackName,
		CanTX: h.player != nil, Squelch: cfg.Squelch}
	for _, b := range Bands {
		h.status.Bands[b] = BandStatus{Band: b.String(), Override: GateAuto}
	}
	return h
}

// Player is the TX side (nil when the hub runs receive-only).
func (h *Hub) Player() *Player { return h.player }

// Subscribe adds a consumer with room for depth blocks (10 ms each). withTX
// fills Block.TX (the recorder's third channel).
func (h *Hub) Subscribe(name string, depth int, withTX bool) *Tap {
	if depth < 1 {
		depth = 1
	}
	t := &Tap{name: name, ch: make(chan Block, depth), hub: h, withTX: withTX}
	h.mu.Lock()
	h.taps[t] = struct{}{}
	h.mu.Unlock()
	return t
}

func (h *Hub) removeTap(t *Tap) {
	h.mu.Lock()
	if _, ok := h.taps[t]; ok {
		delete(h.taps, t)
		t.closeCh()
	}
	h.mu.Unlock()
}

// SetSquelch feeds the hardware squelch (SquelchFTDI) for one band.
func (h *Hub) SetSquelch(b Band, open bool) {
	h.mu.Lock()
	h.hwSquelch[b] = open
	h.mu.Unlock()
}

// SetOverride sets a band's gate override (GateAuto or GateOpen).
func (h *Hub) SetOverride(b Band, mode string) bool {
	if mode != GateAuto && mode != GateOpen {
		return false
	}
	h.mu.Lock()
	h.override[b] = mode
	h.status.Bands[b].Override = mode
	h.mu.Unlock()
	return true
}

// Status returns the latest status snapshot.
func (h *Hub) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.status
	s.Blocks = h.blocks.Load()
	s.Restarts = h.restarts.Load()
	s.Taps = make([]TapStatus, 0, len(h.taps))
	for t := range h.taps {
		s.Taps = append(s.Taps, TapStatus{Name: t.name, Dropped: t.Dropped()})
	}
	if h.player != nil {
		s.TX = h.player.Status()
	}
	return s
}

// Run captures until ctx is done. It reopens the capture device after
// errors (1 s → 10 s back-off) and runs the player alongside.
func (h *Hub) Run(ctx context.Context) {
	if h.player != nil {
		go h.player.run(ctx)
	}
	go h.pollRadio(ctx)
	defer func() {
		h.mu.Lock()
		for t := range h.taps {
			delete(h.taps, t)
			t.closeCh()
		}
		h.status.Running = false
		h.mu.Unlock()
	}()
	backoff := time.Second
	for ctx.Err() == nil {
		src, err := h.cfg.OpenCapture()
		if err != nil {
			h.setErr(err.Error())
			h.log.Warn("audio: capture device unavailable", "device", h.cfg.CaptureName, "err", err, "retry", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 10*time.Second)
			continue
		}
		h.log.Info("audio: capturing", "device", h.cfg.CaptureName, "backend", h.cfg.Backend, "squelch", h.cfg.Squelch)
		h.setErr("")
		err = h.capture(ctx, src)
		src.Close()
		if ctx.Err() != nil {
			return
		}
		h.restarts.Add(1)
		h.setErr(err.Error())
		h.log.Warn("audio: capture stopped, reopening", "err", err)
		backoff = time.Second
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (h *Hub) setErr(msg string) {
	h.mu.Lock()
	h.status.Error = msg
	h.status.Running = msg == ""
	h.mu.Unlock()
}

func (h *Hub) pollRadio(ctx context.Context) {
	if h.cfg.Radio == nil {
		return
	}
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		rc := h.cfg.Radio()
		h.radio.Store(&rc)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// gateFor decides one band's gate. Satellite mode and the override bypass
// it; the software squelch only judges FM.
func gateFor(override string, satMode bool, squelch, mode string, open bool) bool {
	switch {
	case override == GateOpen, satMode, squelch == SquelchOff:
		return true
	case squelch == SquelchSoftware && mode != "" && mode != "FM":
		return true
	}
	return open
}

func (h *Hub) capture(ctx context.Context, src Source) error {
	var (
		soft    = [2]*softSquelch{newSoftSquelch(h.cfg.SoftSquelch), newSoftSquelch(h.cfg.SoftSquelch)}
		meters  [2]meter
		sqPrev  [2]bool
		first   = true
		lastPub time.Time
	)
	for ctx.Err() == nil {
		rx := make([]int16, BlockSamples)
		if err := src.Read(rx); err != nil {
			return err
		}
		now := time.Now()
		seq := h.blocks.Add(1)
		rc := h.radio.Load()

		var sq, gate [2]bool
		var hiss [2]float64
		h.mu.Lock()
		hw, ov := h.hwSquelch, h.override
		h.mu.Unlock()
		for _, b := range Bands {
			for i := int(b); i < len(rx); i += Channels {
				meters[b].add(rx[i])
			}
			switch h.cfg.Squelch {
			case SquelchFTDI:
				sq[b] = hw[b]
			case SquelchSoftware:
				sq[b] = soft[b].block(rx, int(b))
				hiss[b] = soft[b].lastDB
			default:
				sq[b] = true
			}
			gate[b] = gateFor(ov[b], rc.SatMode, h.cfg.Squelch, rc.Mode[b], sq[b])
			if (first || sq[b] != sqPrev[b]) && h.cfg.OnSquelch != nil && h.cfg.Squelch != SquelchOff {
				h.cfg.OnSquelch(b, sq[b], h.cfg.Squelch)
			}
			sqPrev[b] = sq[b]
		}
		first = false

		blk := Block{Seq: seq, T: now.Add(-Period), RX: rx, Open: gate}
		var tx []int16
		h.mu.Lock()
		for t := range h.taps {
			if t.withTX {
				if tx == nil {
					tx = make([]int16, PeriodFrames)
					if h.player != nil {
						h.player.lastTX(tx)
					}
				}
				b := blk
				b.TX = tx
				t.push(b)
			} else {
				t.push(blk)
			}
		}
		h.mu.Unlock()

		if now.Sub(lastPub) >= 100*time.Millisecond {
			lastPub = now
			h.mu.Lock()
			h.status.SatMode = rc.SatMode
			for _, b := range Bands {
				bs := &h.status.Bands[b]
				bs.Squelch, bs.Gate, bs.Level, bs.HissDBFS, bs.Mode = sq[b], gate[b], meters[b].take(), hiss[b], rc.Mode[b]
			}
			h.status.UpdatedAt = now
			h.mu.Unlock()
			if fn := h.onStatus.Load(); fn != nil && *fn != nil {
				(*fn)(h.Status())
			}
		}
	}
	return ctx.Err()
}
