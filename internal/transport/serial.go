package transport

import (
	"errors"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// DefaultBaud is the IC-910 link rate used by the maintainer's setup. The rig
// supports 300..19200 baud (Hamlib ic910_caps serial_rate_min/max).
const DefaultBaud = 19200

// Serial implements Transport over a /dev/ttyUSB* CI-V interface: 8N1, raw,
// no handshake (Hamlib ic910_caps). The port is opened by Open and reopened
// automatically on the next transaction if the adapter disappeared (USB
// unplug), mirroring rigctld's close/reopen on hard errors.
//
// Tests must never call Open on a live radio; use FakeRig (in-memory or over
// a pty) instead.
type Serial struct {
	Path string
	Baud int
	Link LinkConfig

	mu      sync.Mutex
	link    *Link
	f       *os.File
	onAsync func([]byte)
}

// NewSerial returns a Serial for path with the IC-910 defaults.
func NewSerial(path string, baud int, cfg LinkConfig) *Serial {
	if baud <= 0 {
		baud = DefaultBaud
	}
	return &Serial{Path: path, Baud: baud, Link: cfg}
}

// supportedBaud lists the rates the IC-910 CI-V port accepts.
var supportedBaud = map[int]bool{300: true, 1200: true, 4800: true, 9600: true, 19200: true}

// Open opens and configures the port and starts the link reader.
func (s *Serial) Open() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openLocked()
}

func (s *Serial) openLocked() error {
	if s.link != nil && s.link.Err() == nil {
		return nil
	}
	if !supportedBaud[s.Baud] {
		return errors.New("transport: unsupported baud rate for IC-910 (300/1200/4800/9600/19200)")
	}
	f, err := os.OpenFile(s.Path, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return err
	}
	if err := ConfigureRaw(int(f.Fd()), s.Baud); err != nil {
		f.Close()
		return err
	}
	if s.link != nil {
		_ = s.link.Close()
	}
	s.link = NewLink(f, s.Link)
	s.link.SetAsyncHandler(s.onAsync)
	s.f = f
	return nil
}

// Transceive implements Transport.
func (s *Serial) Transceive(frame []byte) (Reply, error) {
	s.mu.Lock()
	if s.link == nil || s.link.Err() != nil {
		if err := s.openLocked(); err != nil {
			s.mu.Unlock()
			return Reply{}, err
		}
	}
	l := s.link
	s.mu.Unlock()
	return l.Transceive(frame)
}

// SetAsyncHandler implements Transport.
func (s *Serial) SetAsyncHandler(fn func([]byte)) {
	s.mu.Lock()
	s.onAsync = fn
	if s.link != nil {
		s.link.SetAsyncHandler(fn)
	}
	s.mu.Unlock()
}

// Close closes the port.
func (s *Serial) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link == nil {
		return nil
	}
	err := s.link.Close()
	s.link = nil
	s.f = nil
	return err
}

// ConfigureRaw puts fd into raw 8N1 mode at baud (any rate, via termios2
// BOTHER), with blocking single-byte reads.
func ConfigureRaw(fd, baud int) error {
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS2)
	if err != nil {
		return err
	}
	t.Iflag = 0
	t.Oflag = 0
	t.Lflag = 0
	t.Cflag &^= unix.CBAUD | unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CRTSCTS
	t.Cflag |= unix.BOTHER | unix.CS8 | unix.CLOCAL | unix.CREAD
	t.Ispeed = uint32(baud)
	t.Ospeed = uint32(baud)
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(fd, unix.TCSETS2, t)
}

var _ Transport = (*Serial)(nil)
var _ Transport = (*Link)(nil)
