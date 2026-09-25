package transport

import (
	"bytes"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

func frame(t *testing.T, r *FakeRig, cmd byte, sub int, data []byte) []byte {
	t.Helper()
	return civ.BuildFrame(r.Addr, civ.CTRLID, cmd, sub, data)
}

func TestFakeRigReadDefaultFreq(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	resp := frame(t, r, civ.C_RD_FREQ, civ.SNone, nil)
	ack, data, err := r.Transceive(resp, true)
	if err != nil || !ack {
		t.Fatalf("read freq: ack=%v err=%v", ack, err)
	}
	want, _ := civ.EncodeFreq(145_000_000)
	if !bytes.Equal(data, want) {
		t.Fatalf("default freq = % X, want % X", data, want)
	}
}

func TestFakeRigSetFreqRoundTrip(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	set := frame(t, r, civ.C_SET_FREQ, civ.SNone, mustBCD(t, 435_000_000))
	if ack, _, _ := r.Transceive(set, false); !ack {
		t.Fatal("set freq: expected ACK")
	}
	if got, want := r.Freq, uint64(435_000_000); got != want {
		t.Fatalf("state freq = %d, want %d", got, want)
	}

	rd := frame(t, r, civ.C_RD_FREQ, civ.SNone, nil)
	ack, data, _ := r.Transceive(rd, true)
	if !ack {
		t.Fatal("read freq: expected ACK")
	}
	if want := mustBCD(t, 435_000_000); !bytes.Equal(data, want) {
		t.Fatalf("read-back = % X, want % X", data, want)
	}
}

func TestFakeRigModeSetGet(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	// USB with narrow passband.
	f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_MODE, int(civ.ModeUSB), []byte{byte(civ.PD_NARROW_2)})
	if ack, _, _ := r.Transceive(f, false); !ack {
		t.Fatal("set mode: expected ACK")
	}
	if r.Mode != civ.ModeUSB || r.Passband != civ.PD_NARROW_2 {
		t.Fatalf("state = %v/%d, want USB/narrow", r.Mode, r.Passband)
	}

	rd := frame(t, r, civ.C_RD_MODE, civ.SNone, nil)
	ack, data, _ := r.Transceive(rd, true)
	if !ack || !bytes.Equal(data, []byte{byte(civ.ModeUSB), byte(civ.PD_NARROW_2)}) {
		t.Fatalf("read mode = % X (ack=%v), want 01 02", data, ack)
	}

	// FM without passband byte.
	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_MODE, int(civ.ModeFM), nil)
	if ack, _, _ := r.Transceive(f, false); !ack {
		t.Fatal("set FM: expected ACK")
	}
	rd = frame(t, r, civ.C_RD_MODE, civ.SNone, nil)
	ack, data, _ = r.Transceive(rd, true)
	if !ack || !bytes.Equal(data, []byte{byte(civ.ModeFM)}) {
		t.Fatalf("read mode = % X (ack=%v), want 05", data, ack)
	}
}

func TestFakeRigVFOSelectAndExchange(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	set := func(sub byte) {
		t.Helper()
		f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_VFO, int(sub), nil)
		if ack, _, _ := r.Transceive(f, false); !ack {
			t.Fatalf("set vfo %02X: expected ACK", sub)
		}
	}

	set(civ.S_VFO_MAIN)
	if r.VFO != civ.S_VFO_MAIN {
		t.Fatalf("vfo = %02X, want MAIN", r.VFO)
	}
	set(civ.S_VFO_XCHG)
	if r.VFO != civ.S_VFO_SUB {
		t.Fatalf("after XCHG vfo = %02X, want SUB", r.VFO)
	}
	set(civ.S_VFO_A)
	set(civ.S_VFO_XCHG)
	if r.VFO != civ.S_VFO_B {
		t.Fatalf("after XCHG vfo = %02X, want B", r.VFO)
	}

	// Invalid sub is NAK'd.
	bad := byte(0x7F)
	f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_VFO, int(bad), nil)
	if ack, _, _ := r.Transceive(f, false); ack {
		t.Fatal("set vfo 7F: expected NAK")
	}
}

func TestFakeRigPTT(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	setPTT := func(on byte) bool {
		f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_PTT, int(civ.S_PTT), []byte{on})
		ack, _, _ := r.Transceive(f, false)
		return ack
	}

	if !setPTT(1) || !r.PTT {
		t.Fatal("PTT on: expected ACK and state true")
	}
	if !setPTT(0) || r.PTT {
		t.Fatal("PTT off: expected ACK and state false")
	}

	r.SetDCD(true)
	if !r.DCD {
		t.Fatal("SetDCD(true): expected DCD true")
	}
}

func TestFakeRigSplitAntAttPower(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_SPL, int(civ.S_SPL_DUP_POS), nil)
	if ack, _, _ := r.Transceive(f, false); !ack || r.Split != civ.S_SPL_DUP_POS {
		t.Fatalf("split: ack=%v state=%02X", r.Split == civ.S_SPL_DUP_POS, r.Split)
	}

	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_ANT, int(civ.S_ANT_2), nil)
	if ack, _, _ := r.Transceive(f, false); !ack || r.Ant != civ.S_ANT_2 {
		t.Fatal("ant 2: expected ACK and state")
	}

	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_ATT, int(civ.S_ATT_20DB), nil)
	if ack, _, _ := r.Transceive(f, false); !ack || r.Att != civ.S_ATT_20DB {
		t.Fatal("att 20dB: expected ACK and state")
	}

	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_PWR, int(civ.S_PWR_STANDBY), nil)
	if ack, _, _ := r.Transceive(f, false); !ack || r.Power != civ.S_PWR_STANDBY {
		t.Fatal("power standby: expected ACK and state")
	}
}

func TestFakeRigLevelsFuncsMeters(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	// Set level AF = 10.
	f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_LVL, int(civ.S_LV_AF), []byte{10})
	if ack, _, _ := r.Transceive(f, false); !ack || r.Levels[civ.S_LV_AF] != 10 {
		t.Fatal("level AF: expected ACK and value 10")
	}

	// Enable VOX.
	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_FUNC, int(civ.S_FUNC_VOX), []byte{1})
	if ack, _, _ := r.Transceive(f, false); !ack || !r.Funcs[civ.S_FUNC_VOX] {
		t.Fatal("func VOX: expected ACK and on")
	}

	// Meter read-back.
	r.SetMeter(civ.S_METER_SQL, 3)
	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_RD_SQSM, int(civ.S_METER_SQL), nil)
	ack, data, _ := r.Transceive(f, true)
	if !ack || !bytes.Equal(data, []byte{3}) {
		t.Fatalf("meter SQL = % X (ack=%v), want 03", data, ack)
	}

	// Unknown meter sub NAKs.
	bad := byte(0x7F)
	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_RD_SQSM, int(bad), nil)
	if ack, _, _ := r.Transceive(f, true); ack {
		t.Fatal("unknown meter: expected NAK")
	}
}

func TestFakeRigToneAndRIT(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	f := civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_TONE, int(civ.S_TONE_RPTR), []byte{79})
	if ack, _, _ := r.Transceive(f, false); !ack || r.Tone != 79 || r.ToneDTCS {
		t.Fatal("tone rptr: expected ACK and value 79")
	}

	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_SET_TONE, int(civ.S_TONE_DTCS), []byte{23})
	if ack, _, _ := r.Transceive(f, false); !ack || r.Tone != 23 || !r.ToneDTCS {
		t.Fatal("tone dtcs: expected ACK and DTCS flag")
	}

	// RIT +100 Hz.
	bcd := mustBCD(t, 100)
	f = civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_RIT, int(civ.S_RIT_RIT), bcd)
	if ack, _, _ := r.Transceive(f, false); !ack || r.RIT != 100 {
		t.Fatal("rit: expected ACK and +100 Hz")
	}
}

func TestFakeRigTrxID(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	f := frame(t, r, civ.C_RD_TRXID, civ.SNone, nil)
	ack, data, _ := r.Transceive(f, true)
	if !ack || string(data) != "IC-910" {
		t.Fatalf("trx id = %q (ack=%v), want IC-910", data, ack)
	}
}

func TestFakeRigNAKs(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	// Wrong address.
	f := civ.BuildFrame(r.Addr+1, civ.CTRLID, civ.C_RD_FREQ, civ.SNone, nil)
	if ack, _, _ := r.Transceive(f, true); ack {
		t.Fatal("wrong address: expected NAK")
	}

	// Unknown command.
	f = frame(t, r, 0x7F, civ.SNone, nil)
	if ack, _, _ := r.Transceive(f, true); ack {
		t.Fatal("unknown command: expected NAK")
	}

	// Malformed (no FI terminator).
	f = []byte{civ.PR, civ.PR, r.Addr, civ.CTRLID, civ.C_RD_FREQ, 0x01}
	if ack, _, _ := r.Transceive(f, true); ack {
		t.Fatal("malformed frame: expected NAK")
	}

	// Set freq with wrong data length.
	f = frame(t, r, civ.C_SET_FREQ, civ.SNone, []byte{1, 2})
	if ack, _, _ := r.Transceive(f, false); ack {
		t.Fatal("short freq data: expected NAK")
	}
}

func TestFakeRigEvents(t *testing.T) {
	r := NewFakeRig()
	defer r.Close()

	type ev struct{ frame []byte }
	ch := make(chan ev, 8)
	r.Events().Register(func(frame []byte) { ch <- ev{frame} })

	frames := [][]byte{
		civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_RD_FREQ, civ.SNone, nil),
		civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_RD_MODE, civ.SNone, nil),
		civ.BuildFrame(r.Addr, civ.CTRLID, civ.C_CTL_PTT, int(civ.S_PTT), []byte{1}),
	}
	for _, f := range frames {
		if err := r.PushTransceive(f); err != nil {
			t.Fatalf("push: %v", err)
		}
	}

	timeout := time.After(2 * time.Second)
	for i, want := range frames {
		select {
		case got := <-ch:
			if !bytes.Equal(got.frame, want) {
				t.Fatalf("event %d = % X, want % X", i, got.frame, want)
			}
		case <-timeout:
			t.Fatalf("event %d: not delivered in order", i)
		}
	}
}

func mustBCD(t *testing.T, hz uint64) []byte {
	t.Helper()
	b, err := civ.EncodeFreq(hz)
	if err != nil {
		t.Fatalf("EncodeFreq(%d): %v", hz, err)
	}
	return b
}
