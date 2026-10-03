package audio

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// TXSource supplies mono 48 kHz audio for DATA IN. The Player pulls one
// period at a time from whichever source the TX arbiter selected.
type TXSource interface {
	// ReadTX fills p (PeriodFrames samples). It returns false when it has
	// nothing to play, and the Player sends silence.
	ReadTX(p []int16) bool
	// Pending is the number of samples queued but not yet played; the
	// arbiter waits for 0 before unkeying a data transmission.
	Pending() int
	// Name identifies the source in status output.
	Name() string
}

// TXStatus is the Player's state.
type TXStatus struct {
	Source  string `json:"source,omitempty"` // empty: gate closed, silence
	Level   Level  `json:"level"`
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
	Periods uint64 `json:"periods"`
}

// Player feeds Line-Out L (DATA IN) from exactly one TXSource, or silence.
// Line-Out R stays silent (reserved for the MIC voice fallback, hardware doc
// §4). It writes continuously so the device never underruns and the TX
// latency stays at the device buffer.
type Player struct {
	open func() (Sink, error)
	log  *slog.Logger

	src     atomic.Pointer[srcBox]
	periods atomic.Uint64
	latency atomic.Int64 // device latency, ns

	mu     sync.Mutex
	last   []int16 // most recent period sent to DATA IN
	meter  meter
	level  Level
	status TXStatus
}

type srcBox struct{ s TXSource }

func newPlayer(open func() (Sink, error), log *slog.Logger) *Player {
	p := &Player{open: open, log: log, last: make([]int16, PeriodFrames)}
	p.latency.Store(int64(4 * Period))
	return p
}

// NewPlayer returns a stand-alone Player (tests, tools); Run must be called.
func NewPlayer(open func() (Sink, error), log *slog.Logger) *Player {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return newPlayer(open, log)
}

// Run plays until ctx is done (for a stand-alone Player).
func (p *Player) Run(ctx context.Context) { p.run(ctx) }

// SetSource opens the gate to src (nil closes it: silence from the next
// period). Only the TX arbiter calls this.
func (p *Player) SetSource(src TXSource) {
	if src == nil {
		p.src.Store(nil)
		return
	}
	p.src.Store(&srcBox{s: src})
}

// Source returns the current source (nil = gate closed).
func (p *Player) Source() TXSource {
	if b := p.src.Load(); b != nil {
		return b.s
	}
	return nil
}

// ErrDrainTimeout is returned when draining took longer than allowed.
var ErrDrainTimeout = errors.New("audio: TX drain timed out")

// Release ends a transmission's audio in the order the arbiter needs before
// it unkeys: when drainSource is set the source's queued audio is played out
// first (bounded by max, Direwolf's frame tail), then the gate closes, then
// the device buffer is allowed to play out. On return, every sample of the
// transmission has reached the DAC.
func (p *Player) Release(drainSource bool, max time.Duration) error {
	deadline := time.Now().Add(max)
	var err error
	if src := p.Source(); src != nil && drainSource {
		for src.Pending() > 0 {
			if time.Now().After(deadline) {
				err = ErrDrainTimeout
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		// The last partial period is in flight; let it be picked up.
		p.waitPeriods(1, time.Until(deadline)+2*Period)
	}
	p.SetSource(nil)
	lat := time.Duration(p.latency.Load())
	n := int((lat+Period-1)/Period) + 1
	p.waitPeriods(n, lat+50*time.Millisecond)
	return err
}

// waitPeriods waits until the player has written n more periods, or max.
func (p *Player) waitPeriods(n int, max time.Duration) {
	target := p.periods.Load() + uint64(n)
	deadline := time.Now().Add(max)
	for p.periods.Load() < target && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

// lastTX copies the most recent DATA IN period into dst (recorder channel 3).
func (p *Player) lastTX(dst []int16) {
	p.mu.Lock()
	copy(dst, p.last)
	p.mu.Unlock()
}

// Status reports the player.
func (p *Player) Status() TXStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.status
	s.Level = p.level
	s.Periods = p.periods.Load()
	if src := p.Source(); src != nil {
		s.Source = src.Name()
	}
	return s
}

func (p *Player) setStatus(running bool, err string) {
	p.mu.Lock()
	p.status.Running, p.status.Error = running, err
	p.mu.Unlock()
}

func (p *Player) run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		sink, err := p.open()
		if err != nil {
			p.setStatus(false, err.Error())
			p.log.Warn("audio: playback device unavailable", "err", err, "retry", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 10*time.Second)
			continue
		}
		p.latency.Store(int64(sink.Latency()))
		p.setStatus(true, "")
		err = p.play(ctx, sink)
		sink.Close()
		if ctx.Err() != nil {
			break
		}
		p.setStatus(false, err.Error())
		p.log.Warn("audio: playback stopped, reopening", "err", err)
		backoff = time.Second
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
	}
	p.setStatus(false, "")
}

func (p *Player) play(ctx context.Context, sink Sink) error {
	mono := make([]int16, PeriodFrames)
	out := make([]int16, BlockSamples)
	var n int
	for ctx.Err() == nil {
		clear(mono)
		if src := p.Source(); src != nil {
			if !src.ReadTX(mono) {
				clear(mono)
			}
		}
		for i, s := range mono {
			out[2*i] = s
			out[2*i+1] = 0
		}
		p.mu.Lock()
		copy(p.last, mono)
		for _, s := range mono {
			p.meter.add(s)
		}
		if n++; n%10 == 0 {
			p.level = p.meter.take()
		}
		p.mu.Unlock()
		if err := sink.Write(out); err != nil {
			return err
		}
		p.periods.Add(1)
	}
	return ctx.Err()
}

// --- TX sources --------------------------------------------------------------------

// VoiceSource is the browser microphone: decoded network audio is pushed in,
// the Player pulls it. A short prefill (jitter buffer) absorbs network
// timing; underruns play silence.
type VoiceSource struct {
	name    string
	ring    *monoRing
	prefill int
	started atomic.Bool
}

// NewVoiceSource returns a voice source with a 60 ms jitter buffer and at
// most 300 ms of queued audio.
func NewVoiceSource(name string) *VoiceSource {
	return &VoiceSource{name: name, ring: newMonoRing(Rate * 3 / 10), prefill: 6 * PeriodFrames}
}

// Push queues 48 kHz mono samples.
func (v *VoiceSource) Push(p []int16) { v.ring.write(p) }

// Reset drops queued audio and re-arms the jitter buffer (on key-up).
func (v *VoiceSource) Reset() {
	v.ring.reset()
	v.started.Store(false)
}

// ReadTX implements TXSource.
func (v *VoiceSource) ReadTX(p []int16) bool {
	if !v.started.Load() {
		if v.ring.len() < v.prefill {
			return false
		}
		v.started.Store(true)
	}
	n := v.ring.read(p)
	clear(p[n:])
	return true
}

// Pending implements TXSource.
func (v *VoiceSource) Pending() int { return v.ring.len() }

// Name implements TXSource.
func (v *VoiceSource) Name() string { return v.name }

// LoopbackSource reads what Direwolf plays into the ALSA loopback
// (snd-aloop) and offers the left channel (Direwolf channel 0, MAIN — the
// only channel that may transmit) as a TX source. The right channel (channel
// 1, SUB, receive-only) is always discarded. While inactive (no TNC lease)
// everything captured is discarded, so stale audio can never reach the radio.
type LoopbackSource struct {
	open   func() (Source, error)
	log    *slog.Logger
	ring   *monoRing
	active atomic.Bool
	err    atomic.Pointer[string]
}

// NewLoopbackSource returns a source over the device opened by open (e.g.
// hw:Loopback,1,0 while Direwolf plays into hw:Loopback,0,0).
func NewLoopbackSource(open func() (Source, error), log *slog.Logger) *LoopbackSource {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &LoopbackSource{open: open, log: log, ring: newMonoRing(2 * Rate)}
}

// Activate starts (true) or stops accepting audio. Starting drops anything
// queued, unless the source is already active (back-to-back frames: the
// previous one may still be playing out); stopping always drops it.
func (l *LoopbackSource) Activate(on bool) {
	if on && l.active.Load() {
		return
	}
	l.ring.reset()
	l.active.Store(on)
}

// Active reports whether the source is accepting audio.
func (l *LoopbackSource) Active() bool { return l.active.Load() }

// silentBelow: a 10 ms block whose left channel stays under this is
// silence (an idle ALSA loopback delivers zeros; AFSK never does).
const silentBelow = 64

// Push queues stereo frames as captured (tests and Run). Silent blocks are
// dropped, so the queue only ever holds a transmission.
func (l *LoopbackSource) Push(stereo []int16) {
	if !l.active.Load() {
		return
	}
	mono := make([]int16, len(stereo)/Channels)
	loud := false
	for i := range mono {
		v := stereo[i*Channels]
		mono[i] = v
		if v > silentBelow || v < -silentBelow {
			loud = true
		}
	}
	// Only whole blocks are judged: a few samples of a transmission's tail
	// can sit near a zero crossing.
	if !loud && len(mono) >= PeriodFrames {
		return
	}
	l.ring.write(mono)
}

// Discard drops everything queued (a refused or aborted transmission).
func (l *LoopbackSource) Discard() { l.ring.reset() }

// Run captures from the loopback until ctx is done, reopening on errors.
func (l *LoopbackSource) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		src, err := l.open()
		if err != nil {
			msg := err.Error()
			l.err.Store(&msg)
			l.log.Warn("audio: TNC TX audio unavailable", "err", err, "retry", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		l.err.Store(nil)
		backoff = time.Second
		buf := make([]int16, BlockSamples)
		some, partial := src.(interface{ ReadSome([]int16) (int, error) })
		for ctx.Err() == nil {
			n := len(buf)
			if partial {
				n, err = some.ReadSome(buf)
			} else {
				err = src.Read(buf)
			}
			if err != nil {
				break
			}
			l.Push(buf[:n])
		}
		src.Close()
		if err != nil && ctx.Err() == nil {
			msg := err.Error()
			l.err.Store(&msg)
			l.log.Warn("audio: TNC loopback read failed, reopening", "err", err)
			time.Sleep(backoff)
		}
	}
}

// Err reports the last device error ("" when capturing).
func (l *LoopbackSource) Err() string {
	if e := l.err.Load(); e != nil {
		return *e
	}
	return ""
}

// ReadTX implements TXSource.
func (l *LoopbackSource) ReadTX(p []int16) bool {
	n := l.ring.read(p)
	clear(p[n:])
	return n > 0
}

// Pending implements TXSource.
func (l *LoopbackSource) Pending() int { return l.ring.len() }

// Name implements TXSource.
func (l *LoopbackSource) Name() string { return "tnc" }
