package transport

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// Defaults for the IC-910 half-duplex serial link (DESIGN.md).
const (
	DefaultBaud = 19200 // Configurable baud rate; IC-910 default.
	DefaultAddr = 0x60  // IC-910 default CI-V address (re_id).
)

// ErrNotOpen is returned when Transceive is called before Open.
var ErrNotOpen = errors.New("transport: serial port not open")

// Serial implements Transport over a /dev/ttyUSB* path using termios (8N1,
// raw mode, configurable baud rate and CI-V address). The port is opened with
// Open; tests must never call Open on a live radio.
type Serial struct {
	Path string // Device path, e.g. /dev/ttyUSB0.
	Baud int    // Baud rate; 0 selects DefaultBaud (19200).
	Addr byte   // CI-V address byte; 0 selects DefaultAddr (0x60).

	f *os.File // open port handle; nil until Open succeeds.
}

// NewSerial returns a Serial for path with default baud and address.
func NewSerial(path string) *Serial {
	return &Serial{Path: path, Baud: DefaultBaud, Addr: DefaultAddr}
}

// supportedBaud is the set of rates CI-V serial links typically use.
var supportedBaud = map[int]bool{
	4800:   true,
	9600:   true,
	19200:  true,
	38400:  true,
	57600:  true,
	115200: true,
}

// validateBaud rejects rates the IC-910 link does not use.
func validateBaud(baud int) error {
	if !supportedBaud[baud] {
		return errors.New("transport: unsupported baud rate")
	}
	return nil
}

// Open opens the port and configures it for CI-V: raw mode, 8N1, CLOCAL|CREAD,
// and the configured baud rate. It must not be called in tests against a live
// radio.
func (s *Serial) Open() error {
	if s.f != nil {
		return nil // already open
	}
	f, err := os.OpenFile(s.Path, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return err
	}
	b := s.Baud
	if b <= 0 {
		b = DefaultBaud
	}
	if err := validateBaud(b); err != nil {
		f.Close()
		return err
	}
	if err := configureTermios(int(f.Fd()), b); err != nil {
		f.Close()
		return err
	}
	s.f = f
	return nil
}

// configureTermios sets the port to raw 8N1 at the given baud rate. Speeds
// are applied through Ispeed/Ospeed with TCSETS2 (Linux termios2), since the
// classic CBAUD bitfield only covers legacy rates.
func configureTermios(fd int, baud int) error {
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	term := *old
	// Raw mode: no canonical processing, no echo, 8N1.
	term.Iflag = 0
	term.Oflag = 0
	term.Lflag = 0
	term.Cflag |= unix.CLOCAL | unix.CREAD | unix.CS8
	term.Cflag &^= unix.PARENB | unix.CSTOPB
	// Blocking reads: one byte minimum, no inter-byte timer.
	term.Cc[unix.VMIN] = 1
	term.Cc[unix.VTIME] = 0
	term.Ispeed = uint32(baud)
	term.Ospeed = uint32(baud)
	return unix.IoctlSetTermios(fd, unix.TCSETS2, &term)
}

// Transceive writes the frame and reads the single ACK/NAK byte. When
// wantData is true it additionally reads the data payload up to the FI byte.
func (s *Serial) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	if s.f == nil {
		return false, nil, ErrNotOpen
	}
	if _, err := s.f.Write(frame); err != nil {
		return false, nil, err
	}
	var b [1]byte
	if _, err := unix.Read(int(s.f.Fd()), b[:]); err != nil {
		return false, nil, err
	}
	ack := b[0] == civ.ACK
	if !wantData {
		return ack, nil, nil
	}
	var data []byte
	for {
		if _, err := unix.Read(int(s.f.Fd()), b[:]); err != nil {
			return false, nil, err
		}
		if b[0] == civ.FI {
			break
		}
		data = append(data, b[0])
	}
	return ack, data, nil
}

// Close closes the port. It is safe to call multiple times.
func (s *Serial) Close() error {
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}
