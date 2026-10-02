package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/preset"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, fresh, err := Open(":memory:")
	if err != nil || !fresh {
		t.Fatalf("open: %v fresh=%v", err, fresh)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenPersistsAndMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "radio-ctl.db")
	s, fresh, err := Open(path)
	if err != nil || !fresh {
		t.Fatalf("first open: %v fresh=%v", err, fresh)
	}
	if err := s.Seed(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, fresh, err = Open(path)
	if err != nil || fresh {
		t.Fatalf("reopen: %v fresh=%v", err, fresh)
	}
	defer s.Close()
	sats, _ := s.Satellites()
	if len(sats) != 4 || sats[0].Name != "AO-7" {
		t.Fatalf("satellites after reopen: %+v", sats)
	}
}

func TestSatelliteCRUD(t *testing.T) {
	s := open(t)
	sat, err := s.CreateSatellite(Satellite{Name: "XW-2A", NoradID: 40903, Transponders: []Transponder{{
		Name: "Linear", Type: TypeLinearInverting, UplinkLowHz: 435_030_000, UplinkHighHz: 435_050_000, UplinkMode: "lsb",
		DownlinkLowHz: 145_665_000, DownlinkHighHz: 145_685_000, DownlinkMode: "usb"}}})
	if err != nil {
		t.Fatal(err)
	}
	if sat.ID == 0 || sat.Status != "active" || sat.Transponders[0].UplinkMode != "LSB" || sat.Transponders[0].UplinkBand != "Sub" {
		t.Fatalf("defaults not applied: %+v", sat)
	}
	if _, err := s.CreateSatellite(Satellite{Name: "xw-2a"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate (case-insensitive) accepted: %v", err)
	}
	sat, err = s.AddTransponder(sat.ID, Transponder{Name: "Beacon FM", UplinkLowHz: 435_100_000, DownlinkLowHz: 145_700_000})
	if err != nil || len(sat.Transponders) != 2 {
		t.Fatalf("add: %v %+v", err, sat)
	}
	tp := sat.Transponders[1]
	tp.ToneHz = 67
	if sat, err = s.UpdateTransponder(sat.ID, tp.ID, tp); err != nil || sat.Transponders[1].ToneHz != 67 {
		t.Fatalf("update tp: %v", err)
	}
	if _, _, err := s.Transponder(sat.ID, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing transponder found")
	}
	if sat, err = s.DeleteTransponder(sat.ID, sat.Transponders[0].ID); err != nil || len(sat.Transponders) != 1 {
		t.Fatalf("delete tp: %v", err)
	}
	if err := s.DeleteSatellite(sat.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM transponders`).Scan(&n)
	if n != 0 {
		t.Fatal("transponders not deleted with their satellite")
	}
	if err := s.DeleteSatellite(sat.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("double delete")
	}
}

func TestTransponderValidation(t *testing.T) {
	bad := []Transponder{
		{Name: "same band", UplinkLowHz: 145_900_000, DownlinkLowHz: 145_800_000},
		{Name: "out of band", UplinkLowHz: 29_400_000, DownlinkLowHz: 145_800_000},
		{Name: "fm range", Type: TypeFM, UplinkLowHz: 145_900_000, UplinkHighHz: 145_950_000, DownlinkLowHz: 435_000_000},
		{Name: "linear no range", Type: TypeLinear, UplinkLowHz: 145_900_000, DownlinkLowHz: 435_000_000, UplinkMode: "USB", DownlinkMode: "USB"},
		{Name: "bad tone", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_000_000, ToneHz: 66},
		{Name: "bad band", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_000_000, UplinkBand: "Left"},
		{Name: "bad mode", Type: TypeLinear, UplinkLowHz: 145_900_000, UplinkHighHz: 145_910_000, DownlinkLowHz: 435_000_000, DownlinkHighHz: 435_010_000, UplinkMode: "AM", DownlinkMode: "USB"},
		{Name: "", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_000_000},
	}
	for _, tp := range bad {
		tp := tp
		if err := tp.Normalize(); err == nil {
			t.Errorf("%q accepted", tp.Name)
		}
	}
}

func TestTune(t *testing.T) {
	inv := Transponder{Type: TypeLinearInverting, UplinkLowHz: 432_125_000, UplinkHighHz: 432_175_000,
		DownlinkLowHz: 145_925_000, DownlinkHighHz: 145_975_000}
	cases := []struct{ in, up, down uint64 }{
		{145_925_000, 432_175_000, 145_925_000}, // bottom of downlink = top of uplink
		{145_975_000, 432_125_000, 145_975_000},
		{0, 432_150_000, 145_950_000},           // centre
		{140_000_000, 432_175_000, 145_925_000}, // clamped
	}
	for _, c := range cases {
		if up, down := inv.Tune(c.in); up != c.up || down != c.down {
			t.Errorf("inverting Tune(%d) = %d/%d, want %d/%d", c.in, up, down, c.up, c.down)
		}
	}
	lin := Transponder{Type: TypeLinear, UplinkLowHz: 1_268_000_000, UplinkHighHz: 1_268_100_000,
		DownlinkLowHz: 435_000_000, DownlinkHighHz: 435_100_000}
	if up, _ := lin.Tune(435_040_000); up != 1_268_040_000 {
		t.Errorf("linear up %d", up)
	}
	fm := Transponder{Type: TypeFM, UplinkLowHz: 145_850_000, DownlinkLowHz: 436_795_000}
	if up, down := fm.Tune(123); up != 145_850_000 || down != 436_795_000 {
		t.Errorf("fm %d %d", up, down)
	}
}

func TestRepeatersAndSimplex(t *testing.T) {
	s := open(t)
	r, err := s.CreateRepeater(Repeater{Name: "W6ABC", OutputHz: 147_120_000, ToneHz: 100})
	if err != nil {
		t.Fatal(err)
	}
	// Quick entry: shift, offset and tone mode filled from the band plan.
	if r.Shift != "+" || r.OffsetHz != 600_000 || r.ToneMode != "tone" {
		t.Fatalf("defaults %+v", r)
	}
	r.Callsign, r.Notes = "W6ABC", "club"
	if r, err = s.UpdateRepeater(r.ID, r); err != nil || r.Callsign != "W6ABC" {
		t.Fatalf("update %v", err)
	}
	if _, err := s.CreateRepeater(Repeater{Name: "bad", OutputHz: 146_940_000, ToneMode: "tone", ToneHz: 88.6}); err == nil {
		t.Fatal("bad tone accepted")
	}
	x, err := s.CreateSimplex(Simplex{Name: "uhf", FreqHz: 446_000_000})
	if err != nil || x.Mode != "FM" {
		t.Fatalf("simplex %v %+v", err, x)
	}
	if err := s.DeleteRepeater(r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSimplex(x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Repeater(r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("repeater still there")
	}
}

func TestSuggestShift(t *testing.T) {
	cases := map[uint64]string{
		146_940_000: "-600000", 147_120_000: "+600000", 146_520_000: "none0", 145_150_000: "-600000",
		444_000_000: "+5000000", 448_500_000: "-5000000", 446_000_000: "none0", 1_284_000_000: "-12000000",
	}
	for hz, want := range cases {
		sh, off := SuggestShift(hz)
		got := sh + strconv.Itoa(off)
		if got != want {
			t.Errorf("SuggestShift(%d) = %s, want %s", hz, got, want)
		}
	}
}

func TestSettings(t *testing.T) {
	s := open(t)
	got, err := s.PutSettings(map[string]any{"theme": "dark", "step_hz": 12500, "ui": map[string]any{"meters": true}})
	if err != nil || got["theme"] != "dark" || got["step_hz"].(float64) != 12500 {
		t.Fatalf("%v %v", err, got)
	}
	got, _ = s.PutSettings(map[string]any{"theme": nil, "step_hz": 5000})
	if _, ok := got["theme"]; ok || got["step_hz"].(float64) != 5000 {
		t.Fatalf("merge/delete: %v", got)
	}
}

func TestYAMLRoundTrip(t *testing.T) {
	a := open(t)
	if err := a.Seed(); err != nil {
		t.Fatal(err)
	}
	a.PutSettings(map[string]any{"theme": "light"})
	y, err := a.ExportYAML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: RS-44", "type: linear_inverting", "uplink_low_hz: 145935000", "theme: light", "version: 1"} {
		if !strings.Contains(string(y), want) {
			t.Errorf("export missing %q", want)
		}
	}
	b := open(t)
	res, err := b.Import(y, ImportReplace)
	if err != nil {
		t.Fatal(err)
	}
	if res.Satellites.Created != 4 || res.Repeaters.Created != 1 || res.Simplex.Created != 2 || res.Settings != 1 {
		t.Fatalf("result %+v", res)
	}
	da, _ := a.Snapshot()
	db, _ := b.Snapshot()
	strip := func(d *Document) {
		d.ExportedAt = ""
		for i := range d.Satellites {
			d.Satellites[i].ID = 0
			for j := range d.Satellites[i].Transponders {
				d.Satellites[i].Transponders[j].ID = 0
			}
		}
		for i := range d.Repeaters {
			d.Repeaters[i].ID = 0
		}
		for i := range d.Simplex {
			d.Simplex[i].ID = 0
		}
	}
	strip(&da)
	strip(&db)
	if !reflect.DeepEqual(da, db) {
		t.Fatalf("round trip differs:\n%+v\n%+v", da, db)
	}
}

func TestImportMergeReplaceAndAtomicity(t *testing.T) {
	s := open(t)
	s.Seed()
	doc := `
satellites:
  - name: SO-50
    notes: updated
    transponders:
      - name: FM
        uplink_low_hz: 145850000
        downlink_low_hz: 436795000
        tone_hz: 67
  - name: PO-101
    transponders:
      - name: FM
        uplink_low_hz: 437500000
        downlink_low_hz: 145900000
        tone_hz: 141.3
`
	res, err := s.Import([]byte(doc), ImportMerge)
	if err != nil || res.Satellites.Updated != 1 || res.Satellites.Created != 1 {
		t.Fatalf("merge %v %+v", err, res)
	}
	sats, _ := s.Satellites()
	if len(sats) != 5 {
		t.Fatalf("merge kept %d satellites", len(sats))
	}
	if so, _ := s.SatelliteByName("so-50"); so.Notes != "updated" {
		t.Fatal("merge did not update")
	}

	// A bad entry anywhere means nothing is imported.
	bad := doc + `
repeaters:
  - name: broken
    output_hz: 1
`
	if _, err := s.Import([]byte(bad), ImportReplace); err == nil || !strings.Contains(err.Error(), `repeaters[0] "broken"`) {
		t.Fatalf("bad import: %v", err)
	}
	if sats, _ := s.Satellites(); len(sats) != 5 {
		t.Fatal("failed import changed data")
	}
	if _, err := s.Import([]byte("satelites: []\n"), ImportMerge); err == nil {
		t.Fatal("unknown field (typo) accepted")
	}
	if _, err := s.Import([]byte("version: 9\n"), ImportMerge); err == nil {
		t.Fatal("future version accepted")
	}
	if _, err := s.Import([]byte(doc), "overwrite"); err == nil {
		t.Fatal("bad mode accepted")
	}
	// JSON is YAML too.
	if _, err := s.Import([]byte(`{"simplex":[{"name":"json","freq_hz":145550000}]}`), ImportMerge); err != nil {
		t.Fatal(err)
	}
	res, err = s.Import([]byte(doc), ImportReplace)
	if err != nil || res.Satellites.Created != 2 {
		t.Fatalf("replace %v %+v", err, res)
	}
	if rs, _ := s.Repeaters(); len(rs) != 0 {
		t.Fatal("replace kept repeaters")
	}
}

func TestPresetView(t *testing.T) {
	s := open(t)
	s.Seed()
	s.AddTransponder(mustSat(t, s, "RS-44").ID, Transponder{Name: "Beacon", Type: TypeLinear, UplinkLowHz: 145_935_000,
		UplinkHighHz: 145_936_000, DownlinkLowHz: 435_570_000, DownlinkHighHz: 435_571_000, UplinkMode: "CW", DownlinkMode: "CW"})
	v := s.Presets()
	names := []string{}
	for _, p := range v.List() {
		names = append(names, p.Name)
	}
	want := "2m-calling|70cm-calling|AO-7|ISS|RS-44 (Beacon)|RS-44 (Linear)|SO-50|local-146.940"
	if strings.Join(names, "|") != want {
		t.Fatalf("names %q", names)
	}
	so, _ := v.Get("SO-50")
	if so.Satellite.UplinkHz != 145_850_000 || so.Satellite.UplinkToneHz != 67 {
		t.Fatalf("SO-50 preset %+v", so.Satellite)
	}
	ao7, _ := v.Get("AO-7")
	if ao7.Satellite.DownlinkHz != 145_950_000 || ao7.Satellite.UplinkHz != 432_150_000 || !ao7.Satellite.Inverting {
		t.Fatalf("AO-7 centre %+v", ao7.Satellite)
	}
	for _, p := range v.List() {
		if err := p.Validate(); err != nil {
			t.Errorf("derived preset %q invalid: %v", p.Name, err)
		}
	}
	if err := v.Put(preset.Preset{Name: "SO-50", Kind: preset.KindSimplex, Simplex: &preset.Simplex{FreqHz: 145_500_000, Mode: "FM"}}); err == nil {
		t.Fatal("cross-kind name clash accepted")
	}
	if err := v.Put(preset.Preset{Name: "club", Kind: preset.KindRepeater, Repeater: &preset.Repeater{
		OutputHz: 147_120_000, Shift: "+", OffsetHz: 600_000, ToneMode: "none"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RepeaterByName("club"); err != nil {
		t.Fatal("preset PUT did not create a repeater")
	}
	if ok, err := v.Delete("RS-44 (Beacon)"); !ok || err != nil {
		t.Fatal(err)
	}
	if rs := mustSat(t, s, "RS-44"); len(rs.Transponders) != 1 {
		t.Fatal("transponder not deleted")
	}
	if ok, _ := v.Delete("SO-50"); !ok {
		t.Fatal("single-transponder satellite not deleted")
	}
	if ok, _ := v.Delete("nope"); ok {
		t.Fatal("deleted a missing preset")
	}
}

func mustSat(t *testing.T, s *Store, name string) Satellite {
	t.Helper()
	sat, err := s.SatelliteByName(name)
	if err != nil {
		t.Fatal(err)
	}
	return sat
}

func TestImportLegacyPresets(t *testing.T) {
	s := open(t)
	if err := s.ImportPresets(preset.Examples()); err != nil {
		t.Fatal(err)
	}
	rs, _ := s.Repeaters()
	xs, _ := s.SimplexChannels()
	sats, _ := s.Satellites()
	if len(rs) != 1 || len(xs) != 1 || len(sats) != 3 {
		t.Fatalf("migrated %d/%d/%d", len(rs), len(xs), len(sats))
	}
	rs44 := mustSat(t, s, "RS-44")
	if tp := rs44.Transponders[0]; tp.Type != TypeLinearInverting || tp.DownlinkHighHz-tp.DownlinkLowHz != 1000 {
		t.Fatalf("RS-44 %+v", tp)
	}
}

func TestTransponderIDsStableAcrossUpdates(t *testing.T) {
	s := open(t)
	sat, _ := s.CreateSatellite(Satellite{Name: "X", Transponders: []Transponder{
		{Name: "A", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_000_000},
		{Name: "B", UplinkLowHz: 145_910_000, DownlinkLowHz: 435_010_000}}})
	a, b := sat.Transponders[0].ID, sat.Transponders[1].ID
	// Edit B by ID, drop A, add C.
	sat.Transponders = []Transponder{{ID: b, Name: "B2", UplinkLowHz: 145_920_000, DownlinkLowHz: 435_020_000},
		{Name: "C", UplinkLowHz: 145_930_000, DownlinkLowHz: 435_030_000}}
	sat, err := s.UpdateSatellite(sat.ID, sat)
	if err != nil {
		t.Fatal(err)
	}
	if sat.Transponders[0].ID != b || sat.Transponders[0].Name != "B2" || sat.Transponders[1].ID == a {
		t.Fatalf("ids %+v (a=%d b=%d)", sat.Transponders, a, b)
	}
	// A YAML import (no IDs) matches by name and keeps the ID too.
	c := sat.Transponders[1].ID
	if _, err := s.Import([]byte("satellites:\n  - name: X\n    transponders:\n      - name: C\n        uplink_low_hz: 145940000\n        downlink_low_hz: 435040000\n"), ImportMerge); err != nil {
		t.Fatal(err)
	}
	if got := mustSat(t, s, "X"); len(got.Transponders) != 1 || got.Transponders[0].ID != c || got.Transponders[0].UplinkLowHz != 145_940_000 {
		t.Fatalf("after import %+v (c=%d)", got.Transponders, c)
	}
}

func TestToneSource(t *testing.T) {
	st, _, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sat, err := st.CreateSatellite(Satellite{Name: "T", NoradID: 1, Transponders: []Transponder{
		{Name: "tone", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_900_000, ToneHz: 67},
		{Name: "unknown", UplinkLowHz: 145_910_000, DownlinkLowHz: 435_910_000},
		{Name: "none", UplinkLowHz: 145_920_000, DownlinkLowHz: 435_920_000, ToneSource: ToneFromSatnogs},
		{Name: "cleared", UplinkLowHz: 145_930_000, DownlinkLowHz: 435_930_000, ToneSource: ToneManual},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tp := range sat.Transponders {
		got[tp.Name] = tp.ToneSource
	}
	want := map[string]string{"tone": ToneManual, "unknown": "", "none": ToneFromSatnogs, "cleared": ""}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: tone_source %q, want %q", k, got[k], v)
		}
	}
	bad := Transponder{Name: "x", UplinkLowHz: 145_900_000, DownlinkLowHz: 435_900_000, ToneSource: "guess"}
	if err := bad.Normalize(); err == nil {
		t.Fatal("bad tone_source accepted")
	}
	// The seed's hand-entered tones are marked manual.
	if err := st.Seed(); err != nil {
		t.Fatal(err)
	}
	so50, _ := st.SatelliteByName("SO-50")
	if so50.Transponders[0].ToneSource != ToneManual {
		t.Fatalf("seed tone source %q", so50.Transponders[0].ToneSource)
	}
	// MarkEdited only affects SatNOGS-sourced satellites.
	if err := st.MarkEdited(sat.ID); err != nil {
		t.Fatal(err)
	}
	if back, _ := st.Satellite(sat.ID); back.Source != SourceManual {
		t.Fatalf("manual satellite became %q", back.Source)
	}
}

func TestMigrationMarksExistingTonesManual(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v2.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:2] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 2`,
		`INSERT INTO satellites (id, name) VALUES (1, 'SO-50')`,
		`INSERT INTO transponders (satellite_id, name, type, uplink_low_hz, uplink_high_hz, downlink_low_hz, downlink_high_hz,
			uplink_mode, downlink_mode, tone_hz) VALUES (1, 'FM', 'fm', 145850000, 145850000, 436795000, 436795000, 'FM', 'FM', 67)`,
		`INSERT INTO transponders (satellite_id, name, type, uplink_low_hz, uplink_high_hz, downlink_low_hz, downlink_high_hz,
			uplink_mode, downlink_mode, tone_hz) VALUES (1, 'FM2', 'fm', 145860000, 145860000, 436805000, 436805000, 'FM', 'FM', 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	st, fresh, err := Open(path)
	if err != nil || fresh {
		t.Fatal(err, fresh)
	}
	defer st.Close()
	sat, _ := st.Satellite(1)
	if sat.Transponders[0].ToneSource != ToneManual || sat.Transponders[1].ToneSource != "" {
		t.Fatalf("after migration: %+v", sat.Transponders)
	}
}

func TestBeaconTransponder(t *testing.T) {
	b := Transponder{Name: "Beacon", Type: TypeBeacon, DownlinkLowHz: 435_605_000}
	if err := b.Normalize(); err != nil {
		t.Fatal(err)
	}
	if b.DownlinkMode != "CW" || b.UplinkMode != "" || b.DownlinkHighHz != 435_605_000 || !b.ReceiveOnly() || !b.Single() {
		t.Fatalf("%+v", b)
	}
	if up, down := b.Tune(0); up != 0 || down != 435_605_000 {
		t.Fatalf("tune %d %d", up, down)
	}
	for _, bad := range []Transponder{
		{Name: "x", Type: TypeBeacon, DownlinkLowHz: 435_605_000, UplinkLowHz: 145_900_000},
		{Name: "x", Type: TypeBeacon, DownlinkLowHz: 435_605_000, ToneHz: 67},
		{Name: "x", Type: TypeBeacon, DownlinkLowHz: 435_605_000, DownlinkHighHz: 435_700_000},
		{Name: "x", Type: TypeBeacon, DownlinkLowHz: 29_400_000},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// Receive-only preset: tunes the downlink receiver, nothing else.
	p := TransponderPreset(Satellite{Name: "RS-44", Transponders: []Transponder{b, b}}, b, 0)
	if err := p.Validate(); err != nil || p.Satellite.UplinkHz != 0 || p.Satellite.DownlinkHz != 435_605_000 {
		t.Fatalf("preset %+v %v", p.Satellite, err)
	}
}
