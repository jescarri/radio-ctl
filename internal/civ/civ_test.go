package civ

import (
	"bytes"
	"testing"
)

func TestToBCD(t *testing.T) {
	cases := []struct {
		name   string
		freq   uint64
		digits int
		want   []byte
	}{
		{"IC-910 145 MHz", 145000000, 10, []byte{0x00, 0x00, 0x00, 0x45, 0x01}},
		{"zero", 0, 10, []byte{0x00, 0x00, 0x00, 0x00, 0x00}},
		{"all nines fit", 9999999999, 10, []byte{0x99, 0x99, 0x99, 0x99, 0x99}},
		{"small digits", 1234, 4, []byte{0x34, 0x12}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ToBCD(tc.freq, tc.digits)
			if err != nil {
				t.Fatalf("ToBCD(%d, %d) error: %v", tc.freq, tc.digits, err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("ToBCD(%d, %d) = % X, want % X", tc.freq, tc.digits, got, tc.want)
			}
		})
	}
}

func TestToBCDRange(t *testing.T) {
	if _, err := ToBCD(10000000000, 10); err == nil {
		t.Fatal("expected ErrBCDRange for value exceeding digit count")
	}
	if _, err := ToBCD(145000000, 9); err == nil {
		t.Fatal("expected error for odd digit count")
	}
}

func TestBCDRoundTrip(t *testing.T) {
	for _, freq := range []uint64{0, 1, 9, 10, 99, 123456789, 145000000, 435000000, 1252000000, 9999999999} {
		bcd, err := ToBCD(freq, 10)
		if err != nil {
			t.Fatalf("ToBCD(%d): %v", freq, err)
		}
		if got := FromBCD(bcd); got != freq {
			t.Fatalf("round trip: FromBCD(ToBCD(%d)) = %d", freq, got)
		}
	}
}

func TestEncodeFreq(t *testing.T) {
	got, err := EncodeFreq(145000000)
	if err != nil {
		t.Fatalf("EncodeFreq: %v", err)
	}
	want := []byte{0x00, 0x00, 0x00, 0x45, 0x01}
	if !bytes.Equal(got, want) {
		t.Fatalf("EncodeFreq(145000000) = % X, want % X", got, want)
	}
}

func TestBuildFrame(t *testing.T) {
	cases := []struct {
		name string
		cmd  byte
		sub  int
		data []byte
		want []byte
	}{
		{
			name: "no sub no data (read freq)",
			cmd:  C_RD_FREQ,
			sub:  SNone,
			want: []byte{0xFE, 0xFE, 0x60, 0xE0, 0x03, 0xFD},
		},
		{
			name: "set freq with BCD data",
			cmd:  C_SET_FREQ,
			sub:  SNone,
			data: []byte{0x00, 0x00, 0x00, 0x45, 0x01},
			want: []byte{0xFE, 0xFE, 0x60, 0xE0, 0x05, 0x00, 0x00, 0x00, 0x45, 0x01, 0xFD},
		},
		{
			name: "set mode USB",
			cmd:  C_SET_MODE,
			sub:  int(ModeUSB),
			want: []byte{0xFE, 0xFE, 0x60, 0xE0, 0x06, 0x01, 0xFD},
		},
		{
			name: "PTT on",
			cmd:  C_CTL_PTT,
			sub:  S_PTT,
			data: []byte{0x01},
			want: []byte{0xFE, 0xFE, 0x60, 0xE0, 0x1C, 0x00, 0x01, 0xFD},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildFrame(0x60, CTRLID, tc.cmd, tc.sub, tc.data)
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("BuildFrame = % X, want % X", got, tc.want)
			}
		})
	}
}

func TestModeMap(t *testing.T) {
	modes := []Mode{ModeLSB, ModeUSB, ModeCW, ModeRTTY, ModeFM}
	for _, m := range modes {
		// Without the quirk the map is identity in both directions.
		if got := EncodeMode(m, false); got != byte(m) {
			t.Fatalf("EncodeMode(%s, false) = %#x", m, got)
		}
		if got := DecodeMode(byte(m), false); got != m {
			t.Fatalf("DecodeMode(%#x, false) = %s", m, got)
		}
	}

	// With the quirk: FM<->RTTY swap on both set and get.
	if got := EncodeMode(ModeFM, true); got != byte(ModeRTTY) {
		t.Fatalf("EncodeMode(FM, quirk) = %#x, want RTTY byte", got)
	}
	if got := EncodeMode(ModeRTTY, true); got != byte(ModeFM) {
		t.Fatalf("EncodeMode(RTTY, quirk) = %#x, want FM byte", got)
	}
	if got := DecodeMode(byte(ModeRTTY), true); got != ModeFM {
		t.Fatalf("DecodeMode(RTTY byte, quirk) = %s, want FM", got)
	}
	if got := DecodeMode(byte(ModeFM), true); got != ModeRTTY {
		t.Fatalf("DecodeMode(FM byte, quirk) = %s, want RTTY", got)
	}

	// Other modes are unaffected by the quirk.
	for _, m := range []Mode{ModeLSB, ModeUSB, ModeCW} {
		if got := EncodeMode(m, true); got != byte(m) {
			t.Fatalf("EncodeMode(%s, quirk) = %#x", m, got)
		}
		if got := DecodeMode(byte(m), true); got != m {
			t.Fatalf("DecodeMode(%#x, quirk) = %s", m, got)
		}
	}

	// Round trip: encode then decode always returns the original mode.
	for _, m := range modes {
		for _, quirk := range []bool{false, true} {
			if got := DecodeMode(EncodeMode(m, quirk), quirk); got != m {
				t.Fatalf("round trip %s (quirk=%v) = %s", m, quirk, got)
			}
		}
	}
}

func TestBCDBERoundTrip(t *testing.T) {
	for _, v := range []uint64{0, 1, 885, 2530, 999999} {
		b, err := ToBCDBE(v, 6)
		if err != nil {
			t.Fatalf("ToBCDBE(%d): %v", v, err)
		}
		if got := FromBCDBE(b); got != v {
			t.Fatalf("FromBCDBE(ToBCDBE(%d)) = %d", v, got)
		}
	}
	// CTCSS 88.5 Hz -> 885 tenths -> big-endian BCD 00 08 85 (Hamlib to_bcd_be).
	b, _ := ToBCDBE(885, 6)
	want := []byte{0x00, 0x08, 0x85}
	if !bytes.Equal(b, want) {
		t.Fatalf("ToBCDBE(885,6) = % X, want % X", b, want)
	}
}
