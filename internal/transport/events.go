package transport

import (
	"sync"
)

// EventFunc is invoked once per unsolicited frame pushed by the radio, in
// arrival order, from a single goroutine.
type EventFunc func(frame []byte)

// EventListener is the transceive-event model: a single consumer goroutine
// that dispatches unsolicited (radio-pushed) frames to a registered callback
// strictly in arrival order. The design is intentionally simple and
// deterministic for tests: one listener, FIFO delivery, no fan-out.
type EventListener struct {
	ch   chan []byte
	done chan struct{}

	mu     sync.Mutex
	fn     EventFunc
	closed bool

	closeOnce sync.Once
}

// NewEventListener starts the listener goroutine.
func NewEventListener() *EventListener {
	l := &EventListener{
		ch:   make(chan []byte, 64),
		done: make(chan struct{}),
	}
	go l.run()
	return l
}

// run consumes queued frames in order and invokes the registered callback.
func (l *EventListener) run() {
	defer close(l.done)
	for frame := range l.ch {
		l.mu.Lock()
		fn := l.fn
		l.mu.Unlock()
		if fn != nil {
			fn(frame)
		}
	}
}

// Register sets the callback invoked for every pushed frame. Calling it again
// replaces the previous callback. It is safe for concurrent use.
func (l *EventListener) Register(fn EventFunc) {
	l.mu.Lock()
	l.fn = fn
	l.mu.Unlock()
}

// Push enqueues an unsolicited frame for delivery to the registered callback.
// It blocks while the queue is full, which bounds memory use under a slow
// callback. After Close it returns ErrClosed.
func (l *EventListener) Push(frame []byte) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return ErrClosed
	}
	select {
	case l.ch <- frame:
		l.mu.Unlock()
		return nil
	default:
		l.mu.Unlock()
	}
	// Queue full: block until the consumer makes room.
	select {
	case l.ch <- frame:
		return nil
	case <-l.done:
		return ErrClosed
	}
}

// Close drains pending frames (delivering them to the callback), stops the
// listener goroutine, and waits for it to exit. Subsequent Push calls return
// ErrClosed.
func (l *EventListener) Close() error {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		l.closed = true
		l.mu.Unlock()
		close(l.ch)
	})
	<-l.done
	return nil
}
