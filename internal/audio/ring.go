package audio

import (
	"sync"
	"sync/atomic"
)

// Tap is one consumer's bounded queue of hub blocks. The hub pushes without
// ever blocking; when the queue is full the block is dropped and counted, so
// a slow consumer only hurts itself. Consumers detect the loss as a gap in
// Block.Seq (the recorder writes silence and an overrun marker there).
//
// Block slices are shared between taps and must be treated as read-only.
type Tap struct {
	name    string
	ch      chan Block
	dropped atomic.Uint64
	once    sync.Once
	hub     *Hub
	withTX  bool
}

// C delivers blocks in capture order; it is closed when the tap is removed
// or the hub stops.
func (t *Tap) C() <-chan Block { return t.ch }

// Name identifies the tap in status output.
func (t *Tap) Name() string { return t.name }

// Dropped is the number of blocks lost because the consumer was too slow.
func (t *Tap) Dropped() uint64 { return t.dropped.Load() }

// Close unsubscribes the tap; its channel is closed. Safe to call twice.
func (t *Tap) Close() {
	if t.hub != nil {
		t.hub.removeTap(t)
	}
}

func (t *Tap) push(b Block) {
	select {
	case t.ch <- b:
	default:
		t.dropped.Add(1)
	}
}

func (t *Tap) closeCh() { t.once.Do(func() { close(t.ch) }) }

// monoRing is a lock-protected FIFO of mono samples, used for TX sources
// (browser voice, the Direwolf loopback) between a network or capture
// goroutine and the Player. It holds at most cap samples; writes beyond that
// drop the oldest audio (latency must not grow without bound).
type monoRing struct {
	mu      sync.Mutex
	buf     []int16
	r, n    int
	dropped uint64
}

func newMonoRing(capacity int) *monoRing { return &monoRing{buf: make([]int16, capacity)} }

func (m *monoRing) write(p []int16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := len(m.buf)
	if len(p) > c {
		p = p[len(p)-c:]
	}
	if over := m.n + len(p) - c; over > 0 {
		m.r = (m.r + over) % c
		m.n -= over
		m.dropped += uint64(over)
	}
	w := (m.r + m.n) % c
	for _, s := range p {
		m.buf[w] = s
		w++
		if w == c {
			w = 0
		}
	}
	m.n += len(p)
}

// read copies up to len(p) samples into p and returns how many it copied.
func (m *monoRing) read(p []int16) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := min(len(p), m.n)
	c := len(m.buf)
	for i := 0; i < k; i++ {
		p[i] = m.buf[m.r]
		m.r++
		if m.r == c {
			m.r = 0
		}
	}
	m.n -= k
	return k
}

func (m *monoRing) len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n
}

func (m *monoRing) reset() {
	m.mu.Lock()
	m.r, m.n = 0, 0
	m.mu.Unlock()
}
