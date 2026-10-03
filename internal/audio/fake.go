package audio

import (
	"math"
	"sync"
	"time"
)

// FakeSource is a synthetic receiver pair for --fake-rig runs, the e2e tests
// and the unit tests. MAIN alternates a 1 kHz "signal" (a clean tone, the
// receiver quieted) with open-squelch FM hiss; SUB is hiss throughout. The
// software squelch therefore opens and closes on MAIN and stays shut on SUB,
// exactly as with a real idle band.
type FakeSource struct {
	// On and Off are the MAIN signal/hiss durations (default 3 s / 4 s).
	On, Off time.Duration
	// Unpaced makes Read return immediately (tests); otherwise it sleeps to
	// deliver real-time audio.
	Unpaced bool

	mu     sync.Mutex
	frames uint64
	rng    uint32
	start  time.Time
	closed bool
}

func (f *FakeSource) noise() float64 {
	// xorshift32: deterministic, allocation-free white noise.
	if f.rng == 0 {
		f.rng = 2463534242
	}
	f.rng ^= f.rng << 13
	f.rng ^= f.rng >> 17
	f.rng ^= f.rng << 5
	return float64(int32(f.rng)) / float64(math.MaxInt32)
}

// Read implements Source.
func (f *FakeSource) Read(buf []int16) error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return ErrClosed
	}
	if f.start.IsZero() {
		f.start = time.Now()
	}
	on, off := f.On, f.Off
	if on <= 0 {
		on = 3 * time.Second
	}
	if off <= 0 {
		off = 4 * time.Second
	}
	cycle := uint64((on + off).Seconds() * Rate)
	onFrames := uint64(on.Seconds() * Rate)
	for i := 0; i+1 < len(buf); i += Channels {
		n := f.frames
		f.frames++
		var m float64
		if n%cycle < onFrames {
			m = 0.25*math.Sin(2*math.Pi*1000*float64(n)/Rate) + 0.003*f.noise()
		} else {
			m = 0.2 * f.noise()
		}
		buf[i] = int16(m * 32767)
		buf[i+1] = int16(0.2 * f.noise() * 32767)
	}
	due := f.start.Add(time.Duration(f.frames) * time.Second / Rate)
	unpaced := f.Unpaced
	f.mu.Unlock()
	if !unpaced {
		if d := time.Until(due); d > 0 {
			time.Sleep(d)
		}
	}
	return nil
}

// Close implements Source.
func (f *FakeSource) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

// NullSink discards playback in real time (it paces like a sound card), and
// keeps a copy of everything written for tests.
type NullSink struct {
	// Keep, when set, records written audio (tests only; unbounded).
	Keep bool
	// Unpaced makes Write return immediately.
	Unpaced bool

	mu      sync.Mutex
	start   time.Time
	frames  uint64
	written []int16
	closed  bool
}

// Write implements Sink.
func (n *NullSink) Write(buf []int16) error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return ErrClosed
	}
	if n.start.IsZero() {
		n.start = time.Now()
	}
	n.frames += uint64(len(buf) / Channels)
	if n.Keep {
		n.written = append(n.written, buf...)
	}
	due := n.start.Add(time.Duration(n.frames)*time.Second/Rate - n.Latency())
	unpaced := n.Unpaced
	n.mu.Unlock()
	if !unpaced {
		if d := time.Until(due); d > 0 {
			time.Sleep(d)
		}
	}
	return nil
}

// Written returns a copy of the recorded playback (Keep only).
func (n *NullSink) Written() []int16 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]int16(nil), n.written...)
}

// Latency implements Sink.
func (n *NullSink) Latency() time.Duration { return 4 * Period }

// Close implements Sink.
func (n *NullSink) Close() error {
	n.mu.Lock()
	n.closed = true
	n.mu.Unlock()
	return nil
}
