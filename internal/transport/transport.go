// Package transport provides the CI-V link layer for the IC-910: the
// Transport interface, a serial implementation over /dev/ttyUSB*, a fake
// rig emulator for CI-free tests, a single-writer FIFO queue that
// serializes Transceive calls from multiple goroutines, and a listener
// model for unsolicited (transceive) frames pushed by the radio.
package transport

import "errors"

// ErrClosed is returned when a Writer or EventListener has been closed.
var ErrClosed = errors.New("transport: already closed")

// Transport is the CI-V link abstraction. Implementations must be safe for
// use behind a Writer, which serializes access from multiple goroutines.
type Transport interface {
	// Transceive sends a raw CI-V frame and returns whether the rig
	// acknowledged (ACK 0xFB vs NAK 0xFA) plus any data bytes read back
	// after the ACK when wantData is true.
	Transceive(frame []byte, wantData bool) (ack bool, resp []byte, err error)
	Close() error
}

// Compile-time interface assertions for the concrete implementations.
var (
	_ Transport = (*Serial)(nil)
	_ Transport = (*FakeRig)(nil)
)
