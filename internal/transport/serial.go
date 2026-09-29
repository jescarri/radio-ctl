package transport

import (
	"errors"
	"fmt"
	"os"
	"time"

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
// civDebug returns true when RADIO_CTL_CIV_DEBUG is set to a non-empty value,
// enabling byte-level logging of every frame sent and received. It is off by
// default and intended for diagnosing live-rig link issues (echo, collisions).
func civDebug() bool {
	return os.Getenv("RADIO_CTL_CIV_DEBUG") != ""
}

func dbgDump(tag string, b []byte) {
	if !civDebug() {
		return
	}
	fmt.Fprintf(os.Stderr, "[civ-debug] %s: % x\n", tag, b)
}

// readFrame reads one CI-V frame: bytes until the FI terminator (inclusive), or
// up to maxBytes. It uses a bounded poll so a silent link does not block forever.
// readFrame reads a CI-V frame from the port. It terminates on the FI (0x0A)
// terminator byte, or — for responses that lack one — after `quiesce` of silence
// once at least one byte has been received. A single quiet poll between bytes is
// NOT treated as end-of-frame: at 19200 baud the rig can have inter-byte gaps
// well over a short poll window while it generates a readback, and stopping on
// the first gap truncates multi-byte responses (freq/mode) into "short/empty
// readback". `window` bounds the total wait.
func (s *Serial) readFrame(maxBytes int, window time.Duration) ([]byte, error) {
	const quiesce = 60 * time.Millisecond // silence that ends a non-FI-terminated frame
	var out []byte
	deadline := time.Now().Add(window)
	lastByte := time.Time{} // when we last received a byte
	for len(out) < maxBytes && time.Now().Before(deadline) {
		fds := []unix.PollFd{{Fd: int32(s.f.Fd()), Events: unix.POLLIN}}
		n, perr := unix.Poll(fds, 20)
		if n == 1 && fds[0].Revents&unix.POLLIN != 0 {
			var b [1]byte
			if r, _ := unix.Read(int(s.f.Fd()), b[:]); r == 1 {
				out = append(out, b[0])
				lastByte = time.Now()
				if b[0] == civ.FI {
					return out, nil // frame complete (terminated by FI)
				}
				continue
			}
		}
		if perr != nil {
			return out, perr
		}
		// No byte this poll. If we have data and the link has been quiet for
		// `quiesce`, the frame is complete (no FI terminator on this response).
		if len(out) > 0 && time.Since(lastByte) >= quiesce {
			return out, nil
		}
	}
	return out, nil
}

func (s *Serial) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	if s.f == nil {
		return false, nil, ErrNotOpen
	}
	// ICOM half-duplex serial loops TX back to RX: the first frame we read is our
	// own echo (byte-identical to what we sent). Discard it and any async frames,
	// then parse the rig's real response. (Hamlib rigs/icom/frame.c send_cmd.)
	// At 19200 baud a readback can occasionally miss our window entirely; for
	// reads (wantData) retry the whole exchange a bounded number of times before
	// reporting no response. Reads are idempotent so re-sending is safe; writes
	// are not retried here — a NAK is meaningful.
	attempts := 1
	if wantData {
		attempts = 3
	}
	var lastErr error
	for a := 0; a < attempts; a++ {
		if _, err := s.f.Write(frame); err != nil {
			return false, nil, err
		}
		dbgDump("TX", frame)
		for i := 0; i < 4; i++ {
			fr, _ := s.readFrame(32, 500*time.Millisecond)
			if len(fr) == 0 {
				break
			}
			dbgDump("RX", fr)
			if isEcho(frame, fr) {
				continue // our own loopback; read the next frame.
			}
			ack, data, perr := parseResponse(frame, fr, wantData)
			if ack || perr == nil {
				return ack, data, perr
			}
			lastErr = perr
		}
		if !wantData {
			break
		}
		time.Sleep(20 * time.Millisecond) // let the rig settle before retrying
	}
	if lastErr != nil {
		return false, nil, lastErr
	}
	return false, nil, errors.New("transport: no response from radio")
}

// isEcho reports whether rx is the loopback echo of tx (byte-identical and
// longer than a bare ACK/NAK), per Hamlib's `memcmp(buf, sendbuf) == 0` check.
func isEcho(tx, rx []byte) bool {
	if len(rx) <= 4 || len(tx) != len(rx) {
		return false
	}
	for i := range tx {
		if tx[i] != rx[i] {
			return false
		}
	}
	return true
}

// parseResponse extracts the ACK bit and data payload from a real response.
// Handles both shapes seen on the wire: a bare ACK/NAK byte (set commands) and a
// full response frame `PR PR x y cmd data… FI` (read commands).
func parseResponse(tx, rx []byte, wantData bool) (bool, []byte, error) {
	// Bare ACK / NAK.
	if len(rx) == 1 {
		return rx[0] == civ.ACK, nil, nil
	}
	// Full response frame: data sits between the command byte and the trailing FI.
	if rx[0] == civ.PR && len(rx) >= 6 && rx[len(rx)-1] == civ.FI {
		data := rx[5 : len(rx)-1]
		return true, append([]byte(nil), data...), nil
	}
	// Fallback: treat as a data run terminated by FI (legacy shape).
	if len(rx) >= 2 && rx[len(rx)-1] == civ.FI {
		data := rx[1 : len(rx)-1]
		return true, append([]byte(nil), data...), nil
	}
	return false, nil, errors.New("transport: unrecognized response shape")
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
