package transport

import "testing"

// These tests exercise Serial configuration logic only. They must NEVER open
// a live radio port (/dev/ttyUSB*).

func TestNewSerialDefaults(t *testing.T) {
	s := NewSerial("/dev/ttyUSB0")
	if s.Path != "/dev/ttyUSB0" {
		t.Fatalf("Path = %q", s.Path)
	}
	if s.Baud != DefaultBaud || DefaultBaud != 19200 {
		t.Fatalf("Baud = %d, want 19200", s.Baud)
	}
	if s.Addr != DefaultAddr || DefaultAddr != 0x60 {
		t.Fatalf("Addr = %#X, want 0x60", s.Addr)
	}
}

func TestValidateBaud(t *testing.T) {
	for _, b := range []int{4800, 9600, 19200, 38400, 57600, 115200} {
		if err := validateBaud(b); err != nil {
			t.Fatalf("validateBaud(%d): %v", b, err)
		}
	}
	if err := validateBaud(12345); err == nil {
		t.Fatal("validateBaud(12345): expected error for unsupported rate")
	}
}

func TestSerialTransceiveBeforeOpen(t *testing.T) {
	s := NewSerial("/dev/ttyUSB0")
	if _, _, err := s.Transceive([]byte{0xFE}, false); err != ErrNotOpen {
		t.Fatalf("Transceive before Open = %v, want ErrNotOpen", err)
	}
}

func TestSerialCloseWithoutOpen(t *testing.T) {
	s := NewSerial("/dev/ttyUSB0")
	if err := s.Close(); err != nil {
		t.Fatalf("Close without Open = %v, want nil", err)
	}
	if err := s.Close(); err != nil { // idempotent
		t.Fatalf("second Close = %v, want nil", err)
	}
}

// TestIsEcho pins the half-duplex loopback discriminator against byte sequences
// captured from a real IC-910 (2025-09): the echo is byte-identical to the sent
// frame; the real response has the same length prefix but different data.
func TestIsEcho(t *testing.T) {
	tx := []byte{0xFE, 0xFE, 0x60, 0xE0, 0x03, 0xFD} // get_freq command
	cases := []struct {
		name string
		rx   []byte
		want bool
	}{
		{"exact echo", []byte{0xFE, 0xFE, 0x60, 0xE0, 0x03, 0xFD}, true},
		{"real response (freq data)", []byte{0xFE, 0xFE, 0xE0, 0x60, 0x03, 0x00, 0x50, 0x42, 0x46, 0x04, 0xFD}, false},
		{"bare ACK", []byte{0xFB}, false},
		{"different length", []byte{0xFE, 0xFE, 0x60, 0xE0, 0x03, 0x01, 0xFD}, false},
	}
	for _, c := range cases {
		if got := isEcho(tx, c.rx); got != c.want {
			t.Errorf("%s: isEcho = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestParseResponse pins response parsing for the three shapes seen on the wire:
// a bare ACK/NAK, a full response frame (read commands), and a legacy data run.
func TestParseResponse(t *testing.T) {
	tx := []byte{0xFE, 0xFE, 0x60, 0xE0, 0x03, 0xFD}

	// Full response frame (real IC-910 get_freq): data is bytes [5:len-1].
	rx := []byte{0xFE, 0xFE, 0xE0, 0x60, 0x03, 0x00, 0x50, 0x42, 0x46, 0x04, 0xFD}
	ack, data, err := parseResponse(tx, rx, true)
	if err != nil || !ack {
		t.Fatalf("full-frame: ack=%v err=%v", ack, err)
	}
	want := []byte{0x00, 0x50, 0x42, 0x46, 0x04}
	if len(data) != len(want) {
		t.Fatalf("full-frame data = % x, want % x", data, want)
	}
	for i := range want {
		if data[i] != want[i] {
			t.Fatalf("full-frame data = % x, want % x", data, want)
		}
	}

	// Bare ACK.
	if ack, _, _ := parseResponse(tx, []byte{0xFB}, false); !ack {
		t.Errorf("bare ACK should be ack=true")
	}
	// Bare NAK.
	if ack, _, _ := parseResponse(tx, []byte{0xFA}, false); ack {
		t.Errorf("bare NAK should be ack=false")
	}

	// Legacy data run (ACK + data + FI).
	rx2 := []byte{0xFB, 0x00, 0x50, 0x42, 0x46, 0x04, 0xFD}
	if ack, data, err := parseResponse(tx, rx2, true); err != nil || !ack || len(data) != 5 {
		t.Errorf("legacy run: ack=%v err=%v data=% x", ack, err, data)
	}
}
