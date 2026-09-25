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

// Writer is a single-writer FIFO queue over a Transport. It serializes
// Transceive calls arriving from any number of goroutines onto exactly one
// in-flight frame at a time, preserving submission order (FIFO). This matches
// the ICOM half-duplex serial constraint: only one command may be outstanding
// on the wire at a time.
type Writer struct {
	t    Transport
	ch   chan writerReq
	done chan struct{}

	closeOnce sync.Once
	closed    bool
	mu        sync.Mutex // guards the closed flag and the queue send
}

// NewWriter wraps t and starts its single writer goroutine.
func NewWriter(t Transport) *Writer {
	w := &Writer{
		t:    t,
		ch:   make(chan writerReq, 64),
		done: make(chan struct{}),
	}
	go w.run()
	return w
}

// run is the single writer loop: it drains requests strictly in FIFO order
// and exits only after Close has closed the channel, so queued requests are
// still honored before shutdown.
func (w *Writer) run() {
	for req := range w.ch {
		ack, resp, err := w.t.Transceive(req.frame, req.wantData)
		req.reply <- writerResp{ack: ack, resp: resp, err: err}
	}
	close(w.done)
}

// Transceive enqueues a frame and blocks until the single writer has issued
// it and the rig has replied. Calls from multiple goroutines are serialized
// in submission order.
func (w *Writer) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return false, nil, ErrClosed
	}
	reply := make(chan writerResp, 1)
	w.ch <- writerReq{frame: frame, wantData: wantData, reply: reply}
	w.mu.Unlock()

	// Prefer an already-delivered reply over the shutdown signal: run() sends
	// every reply before closing done, so a ready reply must win.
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

// Close stops the writer loop after draining queued requests, then waits for
// it to exit. Subsequent Transceive calls return ErrClosed.
func (w *Writer) Close() error {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		w.mu.Unlock()
		close(w.ch)
	})
	<-w.done
	return nil
}
