package preset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

func newRig(t *testing.T) (*rig.Rig, *transport.FakeRig) {
	t.Helper()
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Guard: transport.NoTransmitGuard, Timeout: 300 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Open(false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, f
}

func TestExamplesAreValid(t *testing.T) {
	for _, p := range Examples() {
		if err := p.Validate(); err != nil {
			t.Errorf("%s: %v", p.Name, err)
		}
	}
}

func TestApplyRepeater(t *testing.T) {
	r, f := newRig(t)
	p := Preset{Name: "w1aw-rpt", Kind: KindRepeater, Repeater: &Repeater{
		OutputHz: 147_120_000, Shift: "+", OffsetHz: 600_000, ToneMode: "tsql", ToneHz: 100.0, Memory: 7,
	}}
	steps, err := p.Apply(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) == 0 {
		t.Fatal("no steps reported")
	}
	f.Snapshot(func(f *transport.FakeRig) {
		b := f.Bands[0]
		v := b.VFO[b.Cur]
		switch {
		case v.Freq != 147_120_000 || v.Mode != byte(civ.ModeFM):
			t.Fatalf("vfo %+v", v)
		case b.Duplex != civ.S_SPL_DUP_POS || b.OffsetHz != 600_000:
			t.Fatalf("duplex %x offset %d", b.Duplex, b.OffsetHz)
		case b.RptrTone != 1000 || b.TSQLTone != 1000:
			t.Fatalf("tones %d %d", b.RptrTone, b.TSQLTone)
		case f.Funcs[civ.S_FUNC_TONE] != 1 || f.Funcs[civ.S_FUNC_TSQL] != 1:
			t.Fatal("tone/tsql not enabled")
		case f.Mem[7].Freq != 147_120_000:
			t.Fatalf("memory 7 = %+v", f.Mem[7])
		}
	})
}

func TestApplySatellite(t *testing.T) {
	r, f := newRig(t)
	var p Preset
	for _, e := range Examples() {
		if e.Name == "SO-50" {
			p = e
		}
	}
	if _, err := p.Apply(r); err != nil {
		t.Fatal(err)
	}
	f.Snapshot(func(f *transport.FakeRig) {
		main := f.Bands[0].VFO[f.Bands[0].Cur]
		sub := f.Bands[1].VFO[f.Bands[1].Cur]
		if !f.SatMode {
			t.Fatal("satellite mode off")
		}
		// Default: uplink on SUB, downlink on MAIN. The FakeRig starts with
		// MAIN on 2 m, so applying swapped bands via the IC-910 band exchange.
		if sub.Freq != 145_850_000 || main.Freq != 436_795_000 {
			t.Fatalf("main=%d sub=%d", main.Freq, sub.Freq)
		}
		if f.Bands[1].RptrTone != 670 || f.Funcs[civ.S_FUNC_TONE] != 1 {
			t.Fatalf("uplink tone %d, tone encoder %d", f.Bands[1].RptrTone, f.Funcs[civ.S_FUNC_TONE])
		}
		if f.CurBand != 0 {
			t.Fatal("downlink (MAIN) should be left selected")
		}
	})
	if !r.Snapshot().SatMode {
		t.Fatal("cache does not know satellite mode is on")
	}
}

func TestApplySimplexLeavesSatMode(t *testing.T) {
	r, f := newRig(t)
	f.Snapshot(func(f *transport.FakeRig) { f.SatMode = true })
	p := Preset{Name: "s", Kind: KindSimplex, Simplex: &Simplex{FreqHz: 146_520_000, Mode: "FM"}}
	steps, err := p.Apply(r)
	if err != nil {
		t.Fatal(err)
	}
	if steps[0] != "satellite mode off" {
		t.Fatalf("steps %q", steps)
	}
	f.Snapshot(func(f *transport.FakeRig) {
		if f.SatMode || f.Bands[0].Duplex != civ.S_SPL_SIMPLEX {
			t.Fatalf("sat=%v duplex=%x", f.SatMode, f.Bands[0].Duplex)
		}
	})
}

func TestValidation(t *testing.T) {
	bad := []Preset{
		{Name: "", Kind: KindSimplex, Simplex: &Simplex{FreqHz: 146_520_000, Mode: "FM"}},
		{Name: "x", Kind: KindSimplex, Simplex: &Simplex{FreqHz: 28_000_000, Mode: "FM"}},
		{Name: "x", Kind: KindSimplex, Simplex: &Simplex{FreqHz: 146_520_000, Mode: "AM"}},
		{Name: "x", Kind: KindRepeater, Repeater: &Repeater{OutputHz: 146_940_000, Shift: "-", OffsetHz: 600_000, ToneMode: "tone", ToneHz: 88.6}},
		{Name: "x", Kind: KindSatellite, Satellite: &Satellite{UplinkHz: 145_900_000, UplinkMode: "FM", DownlinkHz: 145_800_000, DownlinkMode: "FM"}},
		{Name: "x", Kind: KindRepeater, Simplex: &Simplex{FreqHz: 146_520_000, Mode: "FM"}},
		{Name: "bad/name", Kind: KindSimplex, Simplex: &Simplex{FreqHz: 146_520_000, Mode: "FM"}},
	}
	for i, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("case %d accepted: %+v", i, p)
		}
	}
	r, _ := newRig(t)
	if _, err := bad[3].Apply(r); rig.CodeOf(err) != rig.EINVAL {
		t.Fatalf("invalid preset applied: %v", err)
	}
}

func TestStorePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "presets.json")
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.List()) != len(Examples()) {
		t.Fatal("examples not offered for a new store")
	}
	p := Preset{Name: "home", Kind: KindSimplex, Simplex: &Simplex{FreqHz: 145_550_000, Mode: "FM"}}
	if err := st.Put(p); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.Delete("RS-44"); !ok || err != nil {
		t.Fatal("delete failed")
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"home"`) || strings.Contains(string(b), "RS-44") {
		t.Fatalf("file content:\n%s", b)
	}
	st2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st2.Get("home"); !ok {
		t.Fatal("preset not persisted")
	}
	if _, ok := st2.Get("RS-44"); ok {
		t.Fatal("deleted preset came back")
	}
	if err := os.WriteFile(path, []byte(`[{"name":"x","kind":"simplex","simplex":{"freq_hz":1,"mode":"FM"}}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("invalid presets file accepted")
	}
}
