package transport

import (
	"errors"
	"fmt"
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
	// HardwarePTT lets SetPTTLine key the RTS ∧ ¬DTR gate (ptt.go), and
	// makes Open fail on a device without RTS/DTR. Off, the lines are still
	// released on every open but can never be put in the keying state.
	HardwarePTT bool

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
	err = control(f, func(fd int) error {
		// TIOCEXCL: other (non-root) opens get EBUSY while we hold the port,
		// so ModemManager or a stray script can't change the lines under us.
		if err := unix.IoctlSetInt(fd, unix.TIOCEXCL, 0); err != nil {
			return fmt.Errorf("transport: TIOCEXCL: %w", err)
		}
		if err := ConfigureRaw(fd, s.Baud); err != nil {
			return err
		}
		// The open asserted RTS and DTR; release both so every open and
		// reopen (USB unplug) starts with the PTT gate idle.
		return s.releaseLines(fd)
	})
	if err != nil {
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
	if s.f != nil {
		_ = control(s.f, func(fd int) error {
			_ = tiocmBic(fd, LineRTS|LineDTR) // unkey first; HUPCL does it again on the last close
			// Drop TIOCEXCL too: if a blocked reader keeps the fd alive past
			// Close (see control), a reopen must not fail with EBUSY.
			return unix.IoctlSetInt(fd, unix.TIOCNXCL, 0)
		})
	}
	err := s.link.Close()
	s.link = nil
	s.f = nil
	return err
}

// control runs fn on f's descriptor without f.Fd(), which would switch the
// file to blocking mode: a reader blocked in read(2) then keeps the tty open
// after Close, so HUPCL never fires and TIOCEXCL locks out the reopen.
func control(f *os.File, fn func(fd int) error) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

// ConfigureRaw puts fd into raw 8N1 mode at baud (any rate, via termios2
// BOTHER), with blocking single-byte reads. HUPCL makes the kernel release
// RTS and DTR on the last close, including a crash, so the PTT gate unkeys.
func ConfigureRaw(fd, baud int) error {
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS2)
	if err != nil {
		return err
	}
	t.Iflag = 0
	t.Oflag = 0
	t.Lflag = 0
	t.Cflag &^= unix.CBAUD | unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CRTSCTS
	t.Cflag |= unix.BOTHER | unix.CS8 | unix.CLOCAL | unix.CREAD | unix.HUPCL
	t.Ispeed = uint32(baud)
	t.Ospeed = uint32(baud)
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(fd, unix.TCSETS2, t)
}

var _ Transport = (*Serial)(nil)
var _ Transport = (*Link)(nil)
