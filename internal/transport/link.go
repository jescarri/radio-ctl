package transport

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// Link defaults (IC-910 caps in Hamlib rigs/icom/ic910.c: timeout 1000 ms,
// retry 3; CI-V address 0x60; controller address CTRLID 0xE0).
const (
	DefaultAddr    = 0x60
	DefaultTimeout = 1000 * time.Millisecond
	DefaultRetries = 3
	maxFrameLen    = 128
)

// LinkConfig configures a Link.
type LinkConfig struct {
	Addr    byte          // radio CI-V address (re_id); 0 selects DefaultAddr
	Ctrl    byte          // controller address; 0 selects civ.CTRLID
	Timeout time.Duration // per-attempt reply timeout; 0 selects DefaultTimeout
	Retries int           // extra attempts after the first; <0 selects 0, 0 keeps 0
	Guard   Guard         // optional pre-write safety check
	// Trace, when set, receives every frame on the wire: "TX" (sent), "RX"
	// (received reply/echo), "ASYNC" (radio-pushed) and "BLOCK" (refused by
	// the guard).
	Trace func(dir string, frame []byte)
}

func (c LinkConfig) withDefaults() LinkConfig {
	if c.Addr == 0 {
		c.Addr = DefaultAddr
	}
	if c.Ctrl == 0 {
		c.Ctrl = civ.CTRLID
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	if c.Retries < 0 {
		c.Retries = 0
	}
	return c
}

// Link is a CI-V transceiver over any byte stream (a serial port, a pty, or an
// in-memory pipe to FakeRig). A background reader splits the stream into
// frames: radio-pushed broadcasts go to the async handler, everything else is
// offered to the one in-flight transaction.
//
// Transaction semantics follow Hamlib rigs/icom/frame.c:
//   - the loopback echo of our own frame is discarded;
//   - frames not addressed to us (another controller on the bus) are ignored;
//   - a 6-byte FB frame is an ACK, a 6-byte FA frame a NAK (never retried);
//   - a data reply must carry our command byte (and sub-command, if any);
//   - timeouts and collisions are retried Retries times, 100 ms apart.
type Link struct {
	cfg LinkConfig
	rw  io.ReadWriter

	txMu    sync.Mutex  // one transaction on the bus at a time
	replies chan []byte // non-async frames from the reader

	asyncMu sync.RWMutex
	onAsync func([]byte)

	closeOnce  sync.Once
	closed     chan struct{}
	readerDone chan struct{}

	errMu   sync.Mutex
	readErr error // terminal reader error (port gone)
}

// NewLink starts a Link over rw. Closing the Link closes rw when it is an
// io.Closer.
func NewLink(rw io.ReadWriter, cfg LinkConfig) *Link {
	l := &Link{
		cfg:        cfg.withDefaults(),
		rw:         rw,
		replies:    make(chan []byte, 32),
		closed:     make(chan struct{}),
		readerDone: make(chan struct{}),
	}
	go l.readLoop()
	return l
}

// SetAsyncHandler implements Transport.
func (l *Link) SetAsyncHandler(fn func(frame []byte)) {
	l.asyncMu.Lock()
	l.onAsync = fn
	l.asyncMu.Unlock()
}

// Err returns the reader's terminal error, if the underlying stream failed.
func (l *Link) Err() error {
	l.errMu.Lock()
	defer l.errMu.Unlock()
	return l.readErr
}

// Close stops the reader and closes the stream.
func (l *Link) Close() error {
	var err error
	l.closeOnce.Do(func() {
		close(l.closed)
		if c, ok := l.rw.(io.Closer); ok {
			err = c.Close()
		}
	})
	return err
}

func (l *Link) trace(dir string, b []byte) {
	if l.cfg.Trace != nil {
		l.cfg.Trace(dir, b)
	}
}

// readLoop assembles frames from the byte stream (Hamlib read_icom_frame):
// a frame starts at FE FE and ends at FD, or at the COL byte on a collision.
// A lone leading FE is repaired to FE FE (icom_frame_fix_preamble) and a new
// preamble in the middle of a frame resynchronizes.
func (l *Link) readLoop() {
	defer close(l.readerDone)
	buf := make([]byte, 256)
	var cur []byte
	for {
		n, err := l.rw.Read(buf)
		for _, c := range buf[:n] {
			switch {
			case c == civ.PR:
				switch {
				case len(cur) == 2:
					// Extra preamble bytes (e.g. power-up wake string): keep FE FE.
				case len(cur) > 2:
					cur = append(cur[:0], c) // resync on a new frame
				default:
					cur = append(cur, c)
				}
			case len(cur) == 0:
				// Noise outside a frame.
			default:
				if len(cur) == 1 {
					cur = append(cur, civ.PR) // missing second preamble byte
				}
				cur = append(cur, c)
				if c == civ.FI || c == civ.COL {
					l.dispatch(append([]byte(nil), cur...))
					cur = cur[:0]
				} else if len(cur) > maxFrameLen {
					cur = cur[:0]
				}
			}
		}
		if err != nil {
			select {
			case <-l.closed:
			default:
				l.errMu.Lock()
				l.readErr = err
				l.errMu.Unlock()
			}
			return
		}
	}
}

func (l *Link) dispatch(frame []byte) {
	if civ.IsAsync(frame) {
		l.trace("ASYNC", frame)
		l.asyncMu.RLock()
		fn := l.onAsync
		l.asyncMu.RUnlock()
		if fn != nil {
			fn(frame)
		}
		return
	}
	l.trace("RX", frame)
	for {
		select {
		case l.replies <- frame:
			return
		default:
			// Nobody is listening and the buffer is full: drop the oldest so
			// the freshest frames survive for the next transaction.
			select {
			case <-l.replies:
			default:
			}
		}
	}
}

// Transceive implements Transport.
func (l *Link) Transceive(frame []byte) (Reply, error) {
	select {
	case <-l.closed:
		return Reply{}, ErrClosed
	default:
	}
	if l.cfg.Guard != nil {
		if err := l.cfg.Guard(frame); err != nil {
			l.trace("BLOCK", frame)
			return Reply{}, err
		}
	}

	l.txMu.Lock()
	defer l.txMu.Unlock()

	var lastErr error = ErrTimeout
	for attempt := 0; attempt <= l.cfg.Retries; attempt++ {
		if attempt > 0 {
			time.Sleep(100 * time.Millisecond) // icom_transaction back-off
		}
		if err := l.Err(); err != nil {
			return Reply{}, err
		}
		l.drain()
		l.trace("TX", frame)
		if _, err := l.rw.Write(frame); err != nil {
			return Reply{}, err
		}
		rep, err := l.await(frame)
		if err == nil {
			return rep, nil
		}
		lastErr = err
		if !errors.Is(err, ErrTimeout) && !errors.Is(err, ErrCollision) {
			return Reply{}, err
		}
	}
	return Reply{}, lastErr
}

// drain discards replies left over from an earlier, timed-out transaction so
// they cannot be mistaken for the answer to the next command.
func (l *Link) drain() {
	for {
		select {
		case <-l.replies:
		default:
			return
		}
	}
}

func (l *Link) await(sent []byte) (Reply, error) {
	timer := time.NewTimer(l.cfg.Timeout)
	defer timer.Stop()
	for {
		select {
		case <-l.closed:
			return Reply{}, ErrClosed
		case <-l.readerDone:
			if err := l.Err(); err != nil {
				return Reply{}, err
			}
			return Reply{}, ErrClosed
		case <-timer.C:
			return Reply{}, ErrTimeout
		case fr := <-l.replies:
			if bytes.Equal(fr, sent) {
				continue // loopback echo of our own frame
			}
			if fr[len(fr)-1] == civ.COL {
				return Reply{}, ErrCollision
			}
			h, payload, ok := civ.SplitFrame(fr)
			if !ok || h.To != l.cfg.Ctrl || h.From != l.cfg.Addr {
				continue // malformed, or traffic for another controller
			}
			if len(fr) == civ.ACKFrmLen {
				switch h.Cmd {
				case civ.NAK:
					return Reply{ACK: false}, nil
				case civ.ACK:
					return Reply{ACK: true}, nil
				}
			}
			if h.Cmd != sent[4] {
				continue // reply to some other command
			}
			if len(sent) > civ.ACKFrmLen && (len(payload) == 0 || payload[0] != sent[5]) {
				continue // sub-command mismatch
			}
			return Reply{ACK: true, Payload: append([]byte(nil), payload...)}, nil
		}
	}
}
