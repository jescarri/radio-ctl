package rig

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

type env struct {
	r *Rig
	f *transport.FakeRig
}

func newEnv(t *testing.T, cfg Config, guard transport.Guard) *env {
	t.Helper()
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Guard: guard, Timeout: 200 * time.Millisecond})
	cfg.Transport = link
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return &env{r: r, f: f}
}

// sent returns the frames the radio received since the last call, as hex.
func (e *env) sent() []string {
	var out []string
	e.f.Snapshot(func(f *transport.FakeRig) {
		for _, fr := range f.Received {
			out = append(out, fmt.Sprintf("% x", fr))
		}
		f.Received = nil
	})
	return out
}

func (e *env) do(t *testing.T, fn func(s *Session) error) {
	t.Helper()
	if err := e.r.Do(fn); err != nil {
		t.Fatal(err)
	}
}

func expectFrames(t *testing.T, e *env, want ...string) {
	t.Helper()
	got := e.sent()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("CI-V frames:\n got  %q\n want %q", got, want)
	}
}

// Frame encodings, one operation at a time, compared byte-for-byte with what
// Hamlib's icom backend sends (see docs/COMMANDS.md for the derivation).
func TestFrameEncodingsMatchHamlib(t *testing.T) {
	e := newEnv(t, Config{AllowTransmit: false}, nil)
	cases := []struct {
		name string
		fn   func(s *Session) error
		want []string
	}{
		{"set_freq 145.5", func(s *Session) error { return s.SetFreq(VFOCurr, 145_500_000) },
			[]string{"fe fe 60 e0 05 00 00 50 45 01 fd"}},
		{"get_freq", func(s *Session) error { _, err := s.GetFreq(VFOCurr); return err },
			[]string{"fe fe 60 e0 03 fd"}},
		{"set_mode USB normal omits filter", func(s *Session) error { return s.SetMode(VFOCurr, civ.ModeUSB, PassbandNormal) },
			[]string{"fe fe 60 e0 06 01 fd"}},
		{"set_mode CW 600 narrow", func(s *Session) error { return s.SetMode(VFOCurr, civ.ModeCW, 600) },
			[]string{"fe fe 60 e0 06 03 02 fd"}},
		{"set_mode FM 15000 normal filter", func(s *Session) error { return s.SetMode(VFOCurr, civ.ModeFM, 15000) },
			[]string{"fe fe 60 e0 06 05 01 fd"}},
		{"set_level AF 0.5", func(s *Session) error { return s.SetLevel(VFOCurr, "AF", Value{F: 0.5}) },
			[]string{"fe fe 60 e0 14 01 01 27 fd"}},
		{"set_level RFPOWER 1.0", func(s *Session) error { return s.SetLevel(VFOCurr, "RFPOWER", Value{F: 1}) },
			[]string{"fe fe 60 e0 14 0a 02 55 fd"}},
		{"set_level KEYSPD 20", func(s *Session) error { return s.SetLevel(VFOCurr, "KEYSPD", Value{I: 20}) },
			[]string{"fe fe 60 e0 14 0c 00 84 fd"}},
		{"set_level CWPITCH 600", func(s *Session) error { return s.SetLevel(VFOCurr, "CWPITCH", Value{I: 600}) },
			[]string{"fe fe 60 e0 14 09 01 28 fd"}},
		{"set_level ATT 20", func(s *Session) error { return s.SetLevel(VFOCurr, "ATT", Value{I: 20}) },
			[]string{"fe fe 60 e0 11 20 fd"}},
		{"set_level PREAMP 20", func(s *Session) error { return s.SetLevel(VFOCurr, "PREAMP", Value{I: 20}) },
			[]string{"fe fe 60 e0 16 02 01 fd"}},
		{"set_level VOXDELAY 5", func(s *Session) error { return s.SetLevel(VFOCurr, "VOXDELAY", Value{I: 5}) },
			[]string{"fe fe 60 e0 1a 03 05 fd"}},
		{"set_level VOXGAIN 0.5", func(s *Session) error { return s.SetLevel(VFOCurr, "VOXGAIN", Value{F: 0.5}) },
			[]string{"fe fe 60 e0 1a 02 01 27 fd"}},
		{"set_func NB on", func(s *Session) error { return s.SetFunc(VFOCurr, "NB", true) },
			[]string{"fe fe 60 e0 16 22 01 fd"}},
		{"set_func FBKIN on sends 02", func(s *Session) error { return s.SetFunc(VFOCurr, "FBKIN", true) },
			[]string{"fe fe 60 e0 16 47 02 fd"}},
		{"set_func SATMODE on", func(s *Session) error { return s.SetFunc(VFOCurr, "SATMODE", true) },
			[]string{"fe fe 60 e0 1a 07 01 fd"}},
		{"set_func SATMODE off", func(s *Session) error { return s.SetFunc(VFOCurr, "SATMODE", false) },
			[]string{"fe fe 60 e0 1a 07 00 fd"}},
		{"set_func SCOPE on", func(s *Session) error { return s.SetFunc(VFOCurr, "SCOPE", true) },
			[]string{"fe fe 60 e0 1a 08 01 fd"}},
		{"set_func RESUME on", func(s *Session) error { return s.SetFunc(VFOCurr, "RESUME", true) },
			[]string{"fe fe 60 e0 0e d3 fd"}},
		{"set_ctcss_tone 88.5", func(s *Session) error { return s.SetCTCSSTone(VFOCurr, 885) },
			[]string{"fe fe 60 e0 1b 00 00 08 85 fd"}},
		{"set_ctcss_sql 100.0", func(s *Session) error { return s.SetCTCSSSql(VFOCurr, 1000) },
			[]string{"fe fe 60 e0 1b 01 00 10 00 fd"}},
		{"set_rptr_shift -", func(s *Session) error { return s.SetRptrShift(VFOCurr, ShiftMinus) },
			[]string{"fe fe 60 e0 0f 11 fd"}},
		{"set_rptr_shift +", func(s *Session) error { return s.SetRptrShift(VFOCurr, ShiftPlus) },
			[]string{"fe fe 60 e0 0f 12 fd"}},
		{"set_rptr_shift none", func(s *Session) error { return s.SetRptrShift(VFOCurr, ShiftNone) },
			[]string{"fe fe 60 e0 0f 10 fd"}},
		{"set_rptr_offs 600k", func(s *Session) error { return s.SetRptrOffs(VFOCurr, 600_000) },
			[]string{"fe fe 60 e0 0d 00 60 00 fd"}},
		{"set_rptr_offs 5M", func(s *Session) error { return s.SetRptrOffs(VFOCurr, 5_000_000) },
			[]string{"fe fe 60 e0 0d 00 00 05 fd"}},
		{"set_ts 12.5k", func(s *Session) error { return s.SetTS(12500) },
			[]string{"fe fe 60 e0 10 08 fd"}},
		{"set_ts 25k BCD code", func(s *Session) error { return s.SetTS(25000) },
			[]string{"fe fe 60 e0 10 10 fd"}},
		{"set_mem 12", func(s *Session) error { return s.SetMem(VFOCurr, 12) },
			[]string{"fe fe 60 e0 08 12 fd"}},
		{"set_mem 106 call", func(s *Session) error { return s.SetMem(VFOCurr, 106) },
			[]string{"fe fe 60 e0 08 01 06 fd"}},
		{"vfo_op CPY", func(s *Session) error { return s.VFOOp(VFOCurr, OpCPY) },
			[]string{"fe fe 60 e0 07 a0 fd"}},
		{"vfo_op FROM_VFO", func(s *Session) error { return s.VFOOp(VFOCurr, OpFromVFO) },
			[]string{"fe fe 60 e0 09 fd"}},
		{"get_level STRENGTH", func(s *Session) error { _, err := s.GetLevel(VFOCurr, "STRENGTH"); return err },
			[]string{"fe fe 60 e0 15 02 fd"}},
		{"get_dcd", func(s *Session) error { _, err := s.GetDCD(); return err },
			[]string{"fe fe 60 e0 15 01 fd"}},
		{"get_ptt", func(s *Session) error { _, err := s.GetPTT(); return err },
			[]string{"fe fe 60 e0 1c 00 fd"}},
		{"get_rptr_offs", func(s *Session) error { _, err := s.GetRptrOffs(VFOCurr); return err },
			[]string{"fe fe 60 e0 0c fd"}},
		{"scan STOP", func(s *Session) error { return s.Scan(VFOCurr, ScanStop, 0) },
			[]string{"fe fe 60 e0 0e 00 fd"}},
		{"scan MEM", func(s *Session) error { return s.Scan(VFOCurr, ScanMem, 0) },
			[]string{"fe fe 60 e0 08 fd", "fe fe 60 e0 0e 01 fd"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.sent()
			e.do(t, c.fn)
			expectFrames(t, e, c.want...)
		})
	}
}

// Values decoded from the replies the real IC-910 gave during the read-only
// probe (FakeRig is preloaded with that state).
func TestDecodingMatchesLiveRadio(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	e.do(t, func(s *Session) error {
		hz, err := s.GetFreq(VFOCurr)
		if err != nil || hz != 146_940_000 {
			return fmt.Errorf("freq %d %v", hz, err)
		}
		m, w, err := s.GetMode(VFOCurr)
		if err != nil || m != civ.ModeFM || w != 15000 {
			return fmt.Errorf("mode %v %d %v", m, w, err)
		}
		if off, _ := s.GetRptrOffs(VFOCurr); off != 600_000 {
			return fmt.Errorf("offset %d", off)
		}
		if tone, _ := s.GetCTCSSTone(VFOCurr); tone != 885 {
			return fmt.Errorf("tone %d", tone)
		}
		checks := map[string]string{
			"AF": "0.188235", "RF": "1", "SQL": "0.509804", "STRENGTH": "-52", "RAWSTR": "16",
			"RFPOWER": "0.996078", "MICGAIN": "0.352941", "KEYSPD": "17", "CWPITCH": "796",
			"ATT": "0", "PREAMP": "0", "VOXDELAY": "10", "NR": "0.282353", "COMP": "0.501961",
			"VOXGAIN": "0.501961", "ANTIVOX": "0.501961", "IF": "128",
		}
		for name, want := range checks {
			v, err := s.GetLevel(VFOCurr, name)
			if err != nil {
				return fmt.Errorf("%s: %v", name, err)
			}
			got := fmt.Sprint(v.I)
			if levelIsFloat(name) {
				got = strconv.FormatFloat(float64(v.F), 'g', 6, 64)
			}
			if got != want {
				return fmt.Errorf("level %s = %s, want %s (Hamlib 4.6.2 on the live radio)", name, got, want)
			}
		}
		// Hamlib master reports FBKIN only for full break-in (2); the radio is at 1.
		if on, _ := s.GetFunc(VFOCurr, "FBKIN"); on {
			return fmt.Errorf("FBKIN reported on for semi break-in")
		}
		return nil
	})
}

func TestVFOTargetingSelectsAndRestores(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	e.do(t, func(s *Session) error { return s.SetVFO(VFOMain) })
	e.sent()
	e.do(t, func(s *Session) error { return s.SetFreq(VFOSub, 435_310_000) })
	expectFrames(t, e,
		"fe fe 60 e0 07 d1 fd",
		"fe fe 60 e0 05 00 00 31 35 04 fd",
		"fe fe 60 e0 07 d0 fd")
	if e.r.CurrentVFO() != VFOMain {
		t.Fatalf("current VFO = %s", e.r.CurrentVFO())
	}
	e.f.Snapshot(func(f *transport.FakeRig) {
		if f.Bands[1].VFO[f.Bands[1].Cur].Freq != 435_310_000 || f.Bands[0].VFO[0].Freq != 146_940_000 {
			t.Fatal("frequency landed on the wrong band")
		}
	})

	// Targeting the current VFO sends no VFO selection.
	e.do(t, func(s *Session) error { _, err := s.GetFreq(VFOMain); return err })
	expectFrames(t, e, "fe fe 60 e0 03 fd")

	// MainB = select MAIN then VFO B (ic9700_set_vfo).
	e.do(t, func(s *Session) error { return s.SetVFO(VFOMainB) })
	expectFrames(t, e, "fe fe 60 e0 07 d0 fd", "fe fe 60 e0 07 01 fd")
}

func TestSplitMainSubIsSatelliteMode(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	e.do(t, func(s *Session) error { return s.SetVFO(VFOMain) })
	e.sent()
	// Gpredict: S 1 Sub — Hamlib turns SATMODE on instead of sending 0F 01.
	e.do(t, func(s *Session) error { return s.SetSplitVFO(VFOCurr, SplitOn, VFOSub) })
	expectFrames(t, e, "fe fe 60 e0 1a 07 fd", "fe fe 60 e0 1a 07 01 fd")
	if sp, tx := e.r.GetSplitVFO(); sp != SplitOn || tx != VFOSub {
		t.Fatalf("split=%d tx=%s", sp, tx)
	}
	// In satellite mode the TX (uplink) VFO is SUB: set_split_freq swaps to SUB.
	e.do(t, func(s *Session) error { return s.SetSplitFreq(435_795_000) })
	expectFrames(t, e,
		"fe fe 60 e0 07 d1 fd",
		"fe fe 60 e0 05 00 50 79 35 04 fd",
		"fe fe 60 e0 07 d0 fd")
	// Split A/B while in satmode: satmode off first, then 0F 01.
	e.do(t, func(s *Session) error { return s.SetSplitVFO(VFOCurr, SplitOn, VFOB) })
	expectFrames(t, e, "fe fe 60 e0 1a 07 fd", "fe fe 60 e0 1a 07 00 fd", "fe fe 60 e0 0f 01 fd")
}

func TestSetModeNoChangeIsNoOp(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	e.do(t, func(s *Session) error { return s.SetMode(VFOCurr, civ.ModeFM, PassbandNoChange) })
	// rig_set_mode reads the mode first and sends nothing when it already matches.
	expectFrames(t, e, "fe fe 60 e0 04 fd")
	e.do(t, func(s *Session) error { return s.SetMode(VFOCurr, civ.ModeUSB, PassbandNoChange) })
	expectFrames(t, e, "fe fe 60 e0 04 fd", "fe fe 60 e0 06 01 01 fd")
}

func TestErrorsCarryHamlibCodes(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	cases := []struct {
		name string
		fn   func(s *Session) error
		code Code
	}{
		{"tuning step read is NAK'd by the IC-910", func(s *Session) error { _, err := s.GetTS(); return err }, ERJCTED},
		{"out of band freq NAK", func(s *Session) error { return s.SetFreq(VFOCurr, 100_000_000) }, ERJCTED},
		{"non-standard tone", func(s *Session) error { return s.SetCTCSSTone(VFOCurr, 886) }, EINVAL},
		{"unknown level get", func(s *Session) error { _, err := s.GetLevel(VFOCurr, "FOO"); return err }, EINVAL},
		{"read-only level set", func(s *Session) error { return s.SetLevel(VFOCurr, "STRENGTH", Value{I: 1}) }, ENAVAIL},
		{"unknown func set", func(s *Session) error { return s.SetFunc(VFOCurr, "FOO", true) }, ENAVAIL},
		{"unsupported ts", func(s *Session) error { return s.SetTS(7) }, EINVAL},
		{"scan PROG unsupported", func(s *Session) error { return s.Scan(VFOCurr, ScanProg, 0) }, EINVAL},
		{"vfo_op TUNE unsupported", func(s *Session) error { return s.VFOOp(VFOCurr, 0x800) }, EINVAL},
	}
	for _, c := range cases {
		err := e.r.Do(c.fn)
		if got := CodeOf(err); got != c.code {
			t.Errorf("%s: code %s (%v), want %s", c.name, got, err, c.code)
		}
	}
}

func TestTransmitInterlocks(t *testing.T) {
	e := newEnv(t, Config{AllowTransmit: false}, transport.NoTransmitGuard)
	for name, fn := range map[string]func(s *Session) error{
		"ptt on":  func(s *Session) error { return s.SetPTT(true) },
		"ptt off": func(s *Session) error { return s.SetPTT(false) },
		"vox on":  func(s *Session) error { return s.SetFunc(VFOCurr, "VOX", true) },
		"raw ptt": func(s *Session) error {
			_, err := s.SendRaw([]byte{0xfe, 0xfe, 0x60, 0xe0, 0x1c, 0x00, 0x01, 0xfd})
			return err
		},
		"raw cw": func(s *Session) error {
			_, err := s.SendRaw([]byte{0xfe, 0xfe, 0x60, 0xe0, 0x17, 'C', 'Q', 0xfd})
			return err
		},
	} {
		if code := CodeOf(e.r.Do(fn)); code != ERJCTED {
			t.Errorf("%s: code %s, want ERJCTED", name, code)
		}
	}
	for _, fr := range e.sent() {
		if strings.HasPrefix(fr, "fe fe 60 e0 1c 00 0") || strings.HasPrefix(fr, "fe fe 60 e0 17") || fr == "fe fe 60 e0 16 46 01 fd" {
			t.Fatalf("transmit frame reached the radio: %s", fr)
		}
	}
	e.f.Snapshot(func(f *transport.FakeRig) {
		if f.PTT || len(f.CW) > 0 {
			t.Fatal("radio transmitted")
		}
	})
	// Reading PTT stays possible; VOX off is harmless and allowed.
	e.do(t, func(s *Session) error { _, err := s.GetPTT(); return err })
	e.do(t, func(s *Session) error { return s.SetFunc(VFOCurr, "VOX", false) })
}

func TestTransmitAllowedAgainstFakeRig(t *testing.T) {
	// Only against the emulator: with transmit enabled PTT reaches the wire.
	e := newEnv(t, Config{AllowTransmit: true}, nil)
	e.do(t, func(s *Session) error { return s.SetPTT(true) })
	expectFrames(t, e, "fe fe 60 e0 1c 00 01 fd")
	e.do(t, func(s *Session) error { return s.SetPTT(false) })
}

func TestFrontPanelChangesReconciled(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	e.do(t, func(s *Session) error { return s.SetVFO(VFOMain) })
	got := make(chan Event, 8)
	e.r.Bus().Subscribe(func(ev Event) { got <- ev })

	e.f.TurnDial(146_520_000)
	ev := waitEvent(t, got, EventFreq)
	if ev.Hz != 146_520_000 || ev.Source != "radio" || ev.VFO != "Main" {
		t.Fatalf("event %+v", ev)
	}
	if snap := e.r.Snapshot(); snap.VFOs["Main"].FreqHz != 146_520_000 {
		t.Fatalf("cache not reconciled: %+v", snap.VFOs)
	}
	e.f.SetFrontPanelMode(byte(civ.ModeCW), 2)
	ev = waitEvent(t, got, EventMode)
	if ev.Mode != "CW" || ev.Width != 600 {
		t.Fatalf("event %+v", ev)
	}
}

func waitEvent(t *testing.T, ch <-chan Event, kind EventKind) Event {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Kind == kind {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", kind)
		}
	}
}

func TestReadOnlyModeRefreshWorks(t *testing.T) {
	e := newEnv(t, Config{}, transport.ReadOnlyGuard)
	if err := e.r.Open(true); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Do(func(s *Session) error { return s.Refresh() }); err != nil {
		t.Fatal(err)
	}
	snap := e.r.Snapshot()
	if snap.Levels["AF"] == 0 || snap.RptrOffset != 600_000 || snap.CTCSSHz != 88.5 {
		t.Fatalf("snapshot %+v", snap)
	}
	for _, fr := range e.sent() {
		b := hexBytes(fr)
		if !civ.IsReadOnlyFrame(b) {
			t.Fatalf("write in read-only refresh: %s", fr)
		}
	}
	if code := CodeOf(e.r.Do(func(s *Session) error { return s.SetFreq(VFOCurr, 145e6) })); code != ERJCTED {
		t.Fatalf("write not refused in read-only mode: %s", code)
	}
}

func hexBytes(s string) []byte {
	var out []byte
	for _, f := range strings.Fields(s) {
		var b byte
		fmt.Sscanf(f, "%02x", &b)
		out = append(out, b)
	}
	return out
}

func TestMemoryHelpers(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	e.do(t, func(s *Session) error { return s.WriteMemory(VFOCurr, 5) })
	expectFrames(t, e, "fe fe 60 e0 08 05 fd", "fe fe 60 e0 09 fd")
	e.f.Snapshot(func(f *transport.FakeRig) {
		if f.Mem[5].Freq != 146_940_000 {
			t.Fatalf("memory 5 = %+v", f.Mem[5])
		}
	})
	e.do(t, func(s *Session) error { return s.ClearMemory(VFOCurr, 5) })
	expectFrames(t, e, "fe fe 60 e0 08 05 fd", "fe fe 60 e0 0b fd")
	if e.r.MemChannel() != 5 {
		t.Fatalf("mem channel %d", e.r.MemChannel())
	}
}

func TestSendRawReturnsReplyFrame(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	var rep []byte
	e.do(t, func(s *Session) error {
		var err error
		rep, err = s.SendRaw([]byte{0xfe, 0xfe, 0x60, 0xe0, 0x19, 0x00, 0xfd})
		return err
	})
	if !bytes.Equal(rep, []byte{0xfe, 0xfe, 0xe0, 0x60, 0x19, 0x00, 0x60, 0xfd}) {
		t.Fatalf("reply % x", rep)
	}
}

func TestUnknownVFOEntryDroppedOnSelect(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	if err := e.r.Open(false); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.r.Snapshot().VFOs["currVFO"]; ok {
		t.Fatal("phantom currVFO entry after selecting MAIN")
	}
	e.do(t, func(s *Session) error { _, err := s.GetFreq(VFOCurr); return err })
	if e.r.Snapshot().VFOs["Main"].FreqHz != 146_940_000 {
		t.Fatalf("snapshot %+v", e.r.Snapshot().VFOs)
	}
}

func TestBandDisplays(t *testing.T) {
	e := newEnv(t, Config{}, nil)
	if err := e.r.Open(false); err != nil {
		t.Fatal(err)
	}
	got := make(chan Event, 32)
	e.r.Bus().Subscribe(func(ev Event) { got <- ev })
	e.do(t, func(s *Session) error {
		if err := s.SetFreq(VFOSub, 435_310_000); err != nil {
			return err
		}
		if err := s.SetRptrShift(VFOCurr, ShiftMinus); err != nil {
			return err
		}
		if err := s.SetCTCSSTone(VFOCurr, 1000); err != nil {
			return err
		}
		return s.SetFunc(VFOCurr, "TONE", true)
	})
	snap := e.r.Snapshot()
	main, sub := snap.Bands["Main"], snap.Bands["Sub"]
	if snap.Band != "Main" || sub.FreqHz != 435_310_000 || main.Shift != "-" || main.ToneHz != 100 || !main.ToneOn {
		t.Fatalf("bands %+v band=%s", snap.Bands, snap.Band)
	}
	if ev := waitEvent(t, got, EventFreq); ev.VFO != "Sub" {
		t.Fatalf("freq event for %q, want Sub", ev.VFO)
	}

	// Both receivers after a full refresh; the selected VFO is restored.
	e.do(t, func(s *Session) error { return s.RefreshAll() })
	snap = e.r.Snapshot()
	if snap.Bands["Sub"].Mode != "USB" || snap.Bands["Main"].OffsetHz != 600_000 || e.r.CurrentVFO() != VFOMain {
		t.Fatalf("after RefreshAll %+v cur=%s", snap.Bands, e.r.CurrentVFO())
	}

	// A band exchange swaps the displays.
	e.do(t, func(s *Session) error { return s.VFOOp(VFOCurr, OpXCHG) })
	if snap := e.r.Snapshot(); snap.Bands["Main"].FreqHz != 435_310_000 {
		t.Fatalf("after XCHG %+v", snap.Bands)
	}
}

func TestRefreshAllReadOnly(t *testing.T) {
	e := newEnv(t, Config{}, transport.ReadOnlyGuard)
	if err := e.r.Open(true); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Do(func(s *Session) error { return s.RefreshAll() }); err != nil {
		t.Fatal(err)
	}
	if snap := e.r.Snapshot(); snap.Band != "currVFO" || snap.Bands["currVFO"].FreqHz != 146_940_000 {
		t.Fatalf("read-only %+v", snap.Bands)
	}
}
