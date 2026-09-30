// Package transport provides the CI-V link layer for the IC-910: the
// Transport interface, a serial implementation over /dev/ttyUSB* that mirrors
// Hamlib's icom_one_transaction (echo discard, async-frame routing, reply
// matching, ACK/NAK frames, timeout + retry), safety guards that can refuse
// frames before they reach the radio, and a byte-accurate IC-910 emulator
// (FakeRig) for hardware-free tests.
package transport

import (
	"errors"
	"fmt"
)

// Errors returned by Transceive. They map onto Hamlib error codes in the
// surfaces (see rig.Error).
var (
	// ErrClosed: the transport has been closed.
	ErrClosed = errors.New("transport: closed")
	// ErrTimeout: no reply from the radio within the timeout, after retries
	// (Hamlib -RIG_ETIMEOUT).
	ErrTimeout = errors.New("transport: timeout waiting for radio reply")
	// ErrCollision: the bus reported a collision on every attempt
	// (Hamlib -RIG_BUSBUSY).
	ErrCollision = errors.New("transport: CI-V bus collision")
)

// BlockedError is returned when a Guard refused to put a frame on the wire.
type BlockedError struct {
	Frame  []byte
	Reason string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("transport: frame % x blocked: %s", e.Frame, e.Reason)
}

// Reply is the radio's answer to one command frame.
type Reply struct {
	// ACK is true for an ACK frame or a data reply, false for a NAK frame.
	ACK bool
	// Payload holds the bytes after the command byte of a data reply
	// (sub-command echo + data), without the trailing FD. It is nil for bare
	// ACK/NAK frames.
	Payload []byte
}

// Transport is the CI-V link abstraction. Implementations serialize
// concurrent callers internally: one frame is on the half-duplex bus at a time.
type Transport interface {
	// Transceive sends one command frame and waits for the matching reply.
	Transceive(frame []byte) (Reply, error)
	// SetAsyncHandler registers the callback for unsolicited (transceive)
	// frames the radio pushes on its own, e.g. when the dial is turned. The
	// callback runs on the transport's reader goroutine and must not block.
	SetAsyncHandler(fn func(frame []byte))
	Close() error
}

// Guard inspects a frame before it is written and returns a non-nil error to
// refuse it. Guards are the last line of defence for safety policies (read-only
// operation, transmit interlock) and apply to every caller, including raw
// passthrough commands.
type Guard func(frame []byte) error
