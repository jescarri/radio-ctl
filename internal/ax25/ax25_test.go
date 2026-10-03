package ax25

import (
	"bytes"
	"testing"
)

func TestKnownUIFrame(t *testing.T) {
	// WB2OSZ-15>APDW17,WIDE2-1:>hi  (hand-assembled per AX.25 §3.12)
	raw := []byte{
		'A' << 1, 'P' << 1, 'D' << 1, 'W' << 1, '1' << 1, '7' << 1, 0x60, // dst, C=0
		'W' << 1, 'B' << 1, '2' << 1, 'O' << 1, 'S' << 1, 'Z' << 1, 0x60 | 15<<1,
		'W' << 1, 'I' << 1, 'D' << 1, 'E' << 1, '2' << 1, ' ' << 1, 0x60 | 1<<1 | 1, // last
		0x03, 0xf0, '>', 'h', 'i',
	}
	f, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.String(); got != "WB2OSZ-15>APDW17,WIDE2-1:>hi" {
		t.Fatalf("String = %q", got)
	}
	if !f.IsUI() || f.PID != PIDNoL3 {
		t.Fatalf("kind %s pid %#x", f.Kind(), f.PID)
	}
	enc, err := f.Encode()
	if err != nil || !bytes.Equal(enc, raw) {
		t.Fatalf("Encode = % x %v", enc, err)
	}
}

func TestTNC2RoundTrip(t *testing.T) {
	for _, s := range []string{
		"N0CALL>APRS:!4903.50N/07201.75W-Test",
		"VA7RCV-9>APDW17,WIDE1-1,WIDE2-1:=4916.00N/12300.00W>",
		"W1AW>CQ,RELAY*,WIDE2-1:hello",
		"A1B>T2C,D1*,E1*:x",
	} {
		f, err := ParseTNC2(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		raw, err := f.Encode()
		if err != nil {
			t.Fatal(err)
		}
		g, err := Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		want := s
		if s == "A1B>T2C,D1*,E1*:x" {
			want = "A1B>T2C,D1,E1*:x" // only the last repeated digi carries the star
		}
		if g.String() != want {
			t.Fatalf("%s -> %s", s, g.String())
		}
	}
	// "*" on a later digi marks the earlier ones as repeated too.
	f, _ := ParseTNC2("A1B>T2C,D1,E1*,F1:x")
	if !f.Path[0].H || !f.Path[1].H || f.Path[2].H {
		t.Fatalf("H bits %+v", f.Path)
	}
}

func TestControlKinds(t *testing.T) {
	cases := map[byte]string{
		0x3f: "SABM P", 0x73: "UA F", 0x53: "DISC P", 0x1f: "DM F",
		0x03: "UI", 0x41: "RR R2", 0x34: "I R1 S2 P", 0x89: "REJ R4",
	}
	for c, want := range cases {
		f := &Frame{Dst: Address{Call: "A1A", H: true}, Src: Address{Call: "B1B"}, Control: c}
		if want == "UA F" || want == "DM F" {
			f.Dst.H, f.Src.H = false, true // response
		}
		if got := f.ControlString(); got != want {
			t.Errorf("%#x: %q want %q", c, got, want)
		}
	}
}

func TestBadInput(t *testing.T) {
	for _, s := range []string{"", "nocolon", "TOOLONGCALL>APRS:x", "A1B-16>APRS:x", "A1B>APRS,1,2,3,4,5,6,7,8,9:x", "a.b>APRS:x"} {
		if _, err := ParseTNC2(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	for _, b := range [][]byte{nil, {1, 2, 3}, bytes.Repeat([]byte{'A' << 1}, 14)} {
		if _, err := Decode(b); err == nil {
			t.Errorf("% x accepted", b)
		}
	}
}
