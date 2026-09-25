package transport

import (
	"sync"
)

// writerReq is one queued Transceive call.
type writerReq struct {
	frame    []byte
	wantData bool
	reply    chan writerResp
}

// writerResp carries the outcome of one queued Transceive call.
type writerResp struct {
	ack  bool
	resp []byte
	err  error
}

// Writer is a single-writer queue over a Transport with two priority lanes. It
// serializes Transceive calls arriving from any number of goroutines onto
// exactly one in-flight frame at a time (the ICOM half-duplex constraint), but
// drains the high-priority lane before the low-priority lane.
//
// Priority model (active satellite control): writes that change rig state —
// set_freq, set_mode, PTT, RIT/XIT — are high priority and jump ahead of reads
// and background polling (get_meter, get_freq readback). This ensures a client
// like Gpredict driving the VFOs continuously is never starved by a meter
// poller holding the half-duplex link.
type Writer struct {
	t    Transport
	hi   chan writerReq // control writes: drained first.
	lo   chan writerReq // reads / background polling.
	done chan struct{}

	closeOnce sync.Once
	closed    bool
	mu        sync.Mutex // guards the closed flag and lane sends
}

// NewWriter wraps t and starts its single writer goroutine.
func NewWriter(t Transport) *Writer {
	w := &Writer{
		t:    t,
		hi:   make(chan writerReq, 64),
		lo:   make(chan writerReq, 64),
		done: make(chan struct{}),
	}
	go w.run()
	return w
}

// run is the single writer loop. It always prefers a ready high-priority
// request; only when none is pending does it take from the low lane. A blocked
// wait uses select so a newly-arriving write preempts a waiting read. It exits
// only after BOTH lanes are closed and drained (Close).
func (w *Writer) run() {
	defer close(w.done)
	hiOpen, loOpen := true, true
	for hiOpen || loOpen {
		var req writerReq
		taken := false

		// Prefer a ready high-priority request.
		if hiOpen {
			select {
			case r, ok := <-w.hi:
				if !ok {
					hiOpen = false
				} else {
					req, taken = r, true
				}
			default:
			}
		}

		// Otherwise block until a request is available on either lane (a write
		// arriving now preempts a waiting read).
		if !taken {
			select {
			case r, ok := <-w.lo:
				if !ok {
					loOpen = false
				} else {
					req, taken = r, true
				}
			case r, ok := <-w.hi:
				if !ok {
					hiOpen = false
				} else {
					req, taken = r, true
				}
			}
		}

		if !taken {
			continue // a lane just closed; loop to re-evaluate the other.
		}

		ack, resp, err := w.t.Transceive(req.frame, req.wantData)
		req.reply <- writerResp{ack: ack, resp: resp, err: err}
	}
}

// Transceive enqueues a frame on the low-priority lane (reads / polling).
func (w *Writer) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	return w.enqueue(w.lo, frame, wantData)
}

// TransceiveControl enqueues a frame on the high-priority lane (state-changing
// writes: set_freq, set_mode, PTT, RIT/XIT). These jump ahead of queued reads.
func (w *Writer) TransceiveControl(frame []byte, wantData bool) (bool, []byte, error) {
	return w.enqueue(w.hi, frame, wantData)
}

func (w *Writer) enqueue(lane chan writerReq, frame []byte, wantData bool) (bool, []byte, error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return false, nil, ErrClosed
	}
	reply := make(chan writerResp, 1)
	lane <- writerReq{frame: frame, wantData: wantData, reply: reply}
	w.mu.Unlock()

	select {
	case r := <-reply:
		return r.ack, r.resp, r.err
	default:
	}
	select {
	case r := <-reply:
		return r.ack, r.resp, r.err
	case <-w.done:
		return false, nil, ErrClosed
	}
}

// Close stops the writer loop after draining both lanes, then waits for it to
// exit. Subsequent Transceive calls return ErrClosed.
func (w *Writer) Close() error {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		w.mu.Unlock()
		close(w.hi)
		close(w.lo)
	})
	<-w.done
	return nil
}
