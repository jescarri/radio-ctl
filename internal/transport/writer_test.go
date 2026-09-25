package transport

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// echoTransport is a deterministic Transport that records call order and
// tracks how many calls are in flight simultaneously.
type echoTransport struct {
	mu    sync.Mutex
	order []int
	cur   int32 // in-flight count
	max   int32 // observed max concurrency
}

func (e *echoTransport) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	if cur := atomic.AddInt32(&e.cur, 1); cur > atomic.LoadInt32(&e.max) {
		atomic.CompareAndSwapInt32(&e.max, atomic.LoadInt32(&e.max), cur)
	}
	defer atomic.AddInt32(&e.cur, -1)

	id := int(frame[0])
	e.mu.Lock()
	e.order = append(e.order, id)
	e.mu.Unlock()

	resp := []byte(fmt.Sprintf("echo-%d", id))
	return true, resp, nil
}

func (e *echoTransport) Close() error { return nil }

func TestWriterSerializesConcurrentCalls(t *testing.T) {
	t.Parallel()
	echo := &echoTransport{}
	w := NewWriter(echo)
	defer w.Close()

	const goroutines = 8
	const perGoroutine = 16

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				id := byte(base*perGoroutine + i)
				ack, resp, err := w.Transceive([]byte{id}, true)
				if err != nil || !ack {
					t.Errorf("call %d: ack=%v err=%v", id, ack, err)
					return
				}
				if want := fmt.Sprintf("echo-%d", int(id)); string(resp) != want {
					t.Errorf("call %d: resp=%q want %q", id, resp, want)
				}
			}
		}(g)
	}
	wg.Wait()

	if got := len(echo.order); got != goroutines*perGoroutine {
		t.Fatalf("calls = %d, want %d", got, goroutines*perGoroutine)
	}
	if max := atomic.LoadInt32(&echo.max); max != 1 {
		t.Fatalf("max concurrency = %d, want 1 (single writer)", max)
	}
	// Every id must appear exactly once: no call lost or duplicated.
	seen := make(map[int]bool, len(echo.order))
	for _, id := range echo.order {
		if seen[id] {
			t.Fatalf("duplicate call %d in order", id)
		}
		seen[id] = true
	}
}

func TestWriterClose(t *testing.T) {
	t.Parallel()
	w := NewWriter(&echoTransport{})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := w.Close(); err != nil { // idempotent
		t.Fatalf("second Close: %v", err)
	}
	if _, _, err := w.Transceive([]byte{0}, false); err != ErrClosed {
		t.Fatalf("Transceive after Close = %v, want ErrClosed", err)
	}
}

func TestWriterWithFakeRig(t *testing.T) {
	t.Parallel()
	r := NewFakeRig()
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()

	set := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_FREQ, civ.SNone, mustBCD(t, 12_000_000))
	if ack, _, err := w.Transceive(set, false); err != nil || !ack {
		t.Fatalf("set freq via writer: ack=%v err=%v", ack, err)
	}

	rd := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_RD_FREQ, civ.SNone, nil)
	ack, data, err := w.Transceive(rd, true)
	if err != nil || !ack {
		t.Fatalf("read freq via writer: ack=%v err=%v", ack, err)
	}
	want := mustBCD(t, 12_000_000)
	if string(data) != string(want) {
		t.Fatalf("read-back = % X, want % X", data, want)
	}
}

// gatedTransport blocks its first Transceive call until released, so the writer
// is held in-flight while later calls queue up. It records operation order by
// frame[0].
type gatedTransport struct {
	mu      sync.Mutex
	order   []byte
	release chan struct{}
	started bool
}

func (g *gatedTransport) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	g.mu.Lock()
	first := !g.started
	g.started = true
	g.order = append(g.order, frame[0])
	g.mu.Unlock()
	if first {
		<-g.release // hold the writer until released.
	}
	return true, []byte{frame[0]}, nil
}
func (g *gatedTransport) Close() error { return nil }

// TestWriterWritePriority proves a control write jumps ahead of queued reads:
// with the writer held on an in-flight read and two more reads queued, a
// high-priority write must be served before those queued reads.
func TestWriterWritePriority(t *testing.T) {
	t.Parallel()
	g := &gatedTransport{release: make(chan struct{})}
	w := NewWriter(g)
	defer w.Close()

	// In-flight low-priority read (holds the writer).
	go func() { _, _, _ = w.Transceive([]byte{1}, true) }()
	// Let it start and block.
	time.Sleep(50 * time.Millisecond)

	// Queue two more reads (low priority) and one control write (high priority).
	var wg sync.WaitGroup
	for _, id := range []byte{2, 3} {
		wg.Add(1)
		go func(id byte) { defer wg.Done(); _, _, _ = w.Transceive([]byte{id}, true) }(id)
	}
	wg.Add(1)
	go func() { defer wg.Done(); _, _, _ = w.TransceiveControl([]byte{9}, false) }()
	time.Sleep(50 * time.Millisecond)

	// Release the in-flight read; the writer should now serve the write (9)
	// before the queued reads (2, 3).
	close(g.release)
	wg.Wait()
	_, _, _ = w.Transceive([]byte{1}, true) // drain the first call's return

	g.mu.Lock()
	order := append([]byte(nil), g.order...)
	g.mu.Unlock()

	idx9, idx2, idx3 := -1, -1, -1
	for i, b := range order {
		switch b {
		case 9:
			idx9 = i
		case 2:
			if idx2 < 0 {
				idx2 = i
			}
		case 3:
			if idx3 < 0 {
				idx3 = i
			}
		}
	}
	if idx9 == -1 || idx2 == -1 {
		t.Fatalf("order missing ops: %v", order)
	}
	if !(idx9 < idx2 && idx9 < idx3) {
		t.Fatalf("write (9) not served before queued reads; order=%v (idx9=%d idx2=%d idx3=%d)", order, idx9, idx2, idx3)
	}
}
