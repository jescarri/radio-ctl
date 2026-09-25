package transport

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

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
