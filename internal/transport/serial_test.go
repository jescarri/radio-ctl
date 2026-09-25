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
