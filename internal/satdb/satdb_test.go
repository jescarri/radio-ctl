package satdb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// fakeUpstream serves the recorded SatNOGS / CelesTrak responses in testdata.
type fakeUpstream struct {
	*httptest.Server
	hits   atomic.Int32
	fail   atomic.Bool
	catnrs atomic.Int32
	lastUA atomic.Value
}

func newUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	sats, txs, tle := read("satellites.json"), read("transmitters.json"), read("amateur.tle")
	u := &fakeUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.lastUA.Store(r.Header.Get("User-Agent"))
		if u.fail.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch {
		case r.URL.Path == "/api/satellites/":
			w.Write(sats)
		case r.URL.Path == "/api/transmitters/":
			w.Write(txs)
		case r.URL.Path == "/NORAD/elements/gp.php" && r.URL.Query().Get("GROUP") == "amateur":
			w.Write(tle)
		case r.URL.Path == "/NORAD/elements/gp.php" && r.URL.Query().Get("CATNR") != "":
			u.catnrs.Add(1)
			w.Write([]byte("No GP data found\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func newService(t *testing.T, up *fakeUpstream) (*Service, *store.Store) {
	t.Helper()
	st, _, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Seed(); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Offline: up == nil, UserAgent: "radio-ctl-test"}
	if up != nil {
		cfg.SatnogsURL, cfg.CelestrakURL = up.URL, up.URL
	}
	s, err := New(st, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

func TestSyncAndQuery(t *testing.T) {
	up := newUpstream(t)
	s, _ := newService(t, up)
	var events []string
	s.OnChange(func(w string) { events = append(events, w) })

	res, err := s.Sync(context.Background(), "all")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Count != 7 || res[1].Count != 6 {
		t.Fatalf("sync results %+v", res)
	}
	if ua, _ := up.lastUA.Load().(string); ua != "radio-ctl-test" {
		t.Fatalf("user agent %q", ua)
	}
	st := s.Status()
	if st.Satellites != 7 || st.TLEs != 6 || !st.Catalog.OK || !st.TLE.OK || st.Catalog.SyncedAt.IsZero() {
		t.Fatalf("status %+v", st)
	}
	if !strings.Contains(strings.Join(events, ","), "catalog") || !strings.Contains(strings.Join(events, ","), "tles") {
		t.Fatalf("events %v", events)
	}

	// IC-910 quick filter: duplex-workable, alive transmitters only.
	got, total := s.Query(Filter{IC910: true, Alive: true})
	names := []string{}
	for _, e := range got {
		names = append(names, e.Designation)
	}
	if total != len(got) {
		t.Fatalf("total %d vs %d", total, len(got))
	}
	byNorad := map[int]Entry{}
	for _, e := range got {
		byNorad[e.NoradID] = e
	}
	for _, n := range []int{7530, 44909, 43017, 27607, 25544, 20442} {
		if _, ok := byNorad[n]; !ok {
			t.Errorf("IC-910 filter misses %d (got %v)", n, names)
		}
	}
	// XW-2H's FM transponder is dead; its same-band APRS digipeater is
	// worked half duplex on one receiver.
	if e, ok := byNorad[40908]; !ok || e.IC910 != Simplex {
		t.Errorf("XW-2H APRS digi: %+v", e.IC910)
	}
	// Receive-only never narrows it.
	rx, _ := s.Query(Filter{IC910: true, RXOnly: true, Alive: true})
	if len(rx) < len(got) {
		t.Errorf("rx filter %d < transmit %d", len(rx), len(got))
	}
	// Mode, type, band and text filters.
	if ssb, _ := s.Query(Filter{Mode: "ssb", Type: "Transponder", Alive: true}); len(ssb) != 2 {
		t.Errorf("ssb transponders: %d", len(ssb))
	}
	if b23, _ := s.Query(Filter{Band: "23cm"}); len(b23) != 0 {
		t.Errorf("23cm: %d (AO-92 re-entered is excluded)", len(b23))
	}
	if q, _ := s.Query(Filter{Q: "ao91"}); len(q) != 1 || q[0].NoradID != 43017 {
		t.Errorf("q=ao91: %+v", q)
	}
	if q, _ := s.Query(Filter{Q: "25544"}); len(q) != 1 {
		t.Errorf("q=norad: %d", len(q))
	}
	// The seed satellites are already mine.
	mine, _ := s.Query(Filter{Mine: true})
	if len(mine) != 4 {
		t.Errorf("mine: %d", len(mine))
	}
	e, ok := s.Entry(7530)
	if !ok || e.MyID == 0 || !e.HasTLE || e.TLEEpoch == nil || e.Designation != "AO-7" || e.IC910 != Duplex {
		t.Fatalf("entry %+v", e)
	}
	// Paging.
	page, total := s.Query(Filter{Limit: 2, Offset: 1})
	if len(page) != 2 || total != 7 {
		t.Fatalf("paging %d/%d", len(page), total)
	}
}

func TestAddToMineAndRefresh(t *testing.T) {
	up := newUpstream(t)
	s, st := newService(t, up)
	if _, err := s.SyncCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	sat, created, _, err := s.AddToMine(43017, false)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	if sat.Name != "AO-91" || sat.Source != store.SourceSatnogs || len(sat.Transponders) != 1 {
		t.Fatalf("%+v", sat)
	}
	tp := sat.Transponders[0]
	// "no CTCSS any longer": SatNOGS states no tone is needed.
	if tp.Type != store.TypeFM || tp.UplinkLowHz != 435_250_000 || tp.DownlinkLowHz != 145_960_000 || tp.ToneHz != 0 ||
		tp.ToneSource != store.ToneFromSatnogs || tp.SatnogsUUID == "" {
		t.Fatalf("%+v", tp)
	}
	// Existing (seeded) satellite: refused unless replace.
	var ex *ErrExists
	if _, _, _, err := s.AddToMine(27607, false); !errors.As(err, &ex) || ex.Sat.Name != "SO-50" {
		t.Fatalf("got %v", err)
	}
	so50, _, _, err := s.AddToMine(27607, true)
	if err != nil {
		t.Fatal(err)
	}
	if so50.Name != "SO-50" || so50.Source != store.SourceSatnogs || len(so50.Transponders) != 1 ||
		so50.Transponders[0].ToneHz != 67 || so50.Transponders[0].ToneSource != store.ToneFromSatnogs ||
		so50.Transponders[0].DownlinkLowHz != 436_793_000 {
		t.Fatalf("SO-50 %+v", so50)
	}
	// RS-44: inverting linear, LSB up / USB down.
	rs, _, _, err := s.AddToMine(44909, true)
	if err != nil {
		t.Fatal(err)
	}
	if r := rs.Transponders[0]; r.Type != store.TypeLinearInverting || r.UplinkMode != "LSB" || r.DownlinkMode != "USB" ||
		r.DownlinkHighHz != 435_670_000 || r.ToneSource != "" {
		t.Fatalf("RS-44 %+v", r)
	}
	// XW-2H: dead FM transponder, same-band APRS digi: the digi is a
	// simplex (half-duplex) channel, the rest receive only.
	xw, _, _, err := s.AddToMine(40908, false)
	if err != nil || len(xw.Transponders) == 0 {
		t.Fatalf("XW-2H: %v %+v", err, xw)
	}
	for _, tp := range xw.Transponders {
		want := store.TypeBeacon
		if strings.Contains(tp.Name, "APRS") {
			want = store.TypeSimplex
		}
		if tp.Type != want {
			t.Fatalf("XW-2H %s is %s, want %s", tp.Name, tp.Type, want)
		}
	}
	if _, _, _, err := s.AddToMine(1, false); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}

	// A catalog sync refreshes satnogs-sourced satellites but not edited ones.
	tp.DownlinkLowHz, tp.DownlinkHighHz = 145_970_000, 145_970_000
	sat.Transponders[0] = tp
	if sat, err = st.UpdateSatellite(sat.ID, sat); err != nil {
		t.Fatal(err)
	}
	so50.Source = store.SourceEdited
	so50.Transponders[0].ToneHz = 0
	if _, err := st.UpdateSatellite(so50.ID, so50); err != nil {
		t.Fatal(err)
	}
	res, err := s.SyncCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Satellites) != 1 || res.Satellites[0] != "AO-91" {
		t.Fatalf("refreshed %v", res.Satellites)
	}
	back, _ := st.Satellite(sat.ID)
	if back.Transponders[0].DownlinkLowHz != 145_960_000 || back.Transponders[0].ID != sat.Transponders[0].ID {
		t.Fatalf("not refreshed / id changed: %+v", back.Transponders[0])
	}
	edited, _ := st.Satellite(so50.ID)
	if edited.Transponders[0].ToneHz != 0 {
		t.Fatal("edited satellite overwritten")
	}
}

func TestFetchTLE(t *testing.T) {
	up := newUpstream(t)
	s, _ := newService(t, up)
	got, err := s.FetchTLE(context.Background(), 12345)
	if err != nil || got {
		t.Fatalf("unknown satellite: %v %v", got, err)
	}
	if up.catnrs.Load() != 1 {
		t.Fatal("CATNR not queried")
	}
	off, _ := newService(t, nil)
	if _, err := off.FetchTLE(context.Background(), 1); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
}

func TestSyncFailureKeepsData(t *testing.T) {
	up := newUpstream(t)
	s, _ := newService(t, up)
	if _, err := s.Sync(context.Background(), "all"); err != nil {
		t.Fatal(err)
	}
	up.fail.Store(true)
	if _, err := s.SyncCatalog(context.Background()); err == nil {
		t.Fatal("sync against a failing upstream succeeded")
	}
	if _, err := s.SyncTLEs(context.Background()); err == nil {
		t.Fatal("tle sync against a failing upstream succeeded")
	}
	st := s.Status()
	if st.Satellites != 7 || st.TLEs != 6 || st.Catalog.OK || st.Catalog.Count != 7 || st.Catalog.SyncedAt.IsZero() ||
		!strings.Contains(st.Catalog.Message, "503") {
		t.Fatalf("status after failure %+v", st)
	}
}

func TestOffline(t *testing.T) {
	s, _ := newService(t, nil)
	if _, err := s.Sync(context.Background(), "all"); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s.Run(ctx, time.Millisecond) // returns at once
	if !s.Status().Offline {
		t.Fatal("status not offline")
	}
}

func TestRunSyncsStaleData(t *testing.T) {
	up := newUpstream(t)
	s, _ := newService(t, up)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx, time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for s.Status().TLEs == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if st := s.Status(); st.Satellites == 0 || st.TLEs == 0 {
		t.Fatalf("background sync did not run: %+v", st)
	}
	// Fresh data: a second pass fetches nothing.
	before := up.hits.Load()
	s.syncStale(context.Background())
	if up.hits.Load() != before {
		t.Fatal("fresh data re-fetched")
	}
}

func TestManualTLE(t *testing.T) {
	s, st := newService(t, nil)
	b, _ := os.ReadFile("testdata/amateur.tle")
	lines := strings.Split(string(b), "\n")
	tle, err := s.SetTLE(strings.Join(lines[0:3], "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if tle.Source != "manual" || tle.NoradID == 0 {
		t.Fatalf("%+v", tle)
	}
	if _, err := s.Orbit(tle.NoradID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Orbit(99999); !errors.Is(err, ErrNoTLE) {
		t.Fatal(err)
	}
	var ve *store.ValidationError
	if _, err := s.SetTLE("nonsense"); !errors.As(err, &ve) {
		t.Fatal(err)
	}
	if err := s.DeleteTLE(tle.NoradID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TLEFor(tle.NoradID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestParseTLEs(t *testing.T) {
	text := "ES'HAIL 2\r\n1 43700U 18090A   26273.19007285  .00000146  00000+0  00000+0 0  9993\r\n" +
		"2 43700   0.0163 241.6469 0001233 325.4250 256.1064  1.00271658 28732\r\ngarbage\n"
	b, _ := os.ReadFile("testdata/amateur.tle")
	all := ParseTLEs(text+string(b), time.Now())
	if len(all) != 7 {
		t.Fatalf("%d sets", len(all))
	}
	if all[0].NoradID != 43700 || all[0].Epoch.Year() != 2026 || all[0].Name != "ES'HAIL 2" {
		t.Fatalf("deep-space set %+v", all[0])
	}
}

func TestConvertHelpers(t *testing.T) {
	cases := map[string]float64{
		"Mode V/U FM Voice CTCSS 67.0 Hz":         67,
		"V/U FM Voice (PL 88.5Hz)":                88.5,
		"MODE U/V FM VOICE CTCSS 67.0Hz":          67,
		"Mode U/V FM Voice (no CTCSS any longer)": 0,
		"PE0SAT - 1k2 BPSK AFSK Tones":            0,
		"Tone 141.3 Hz":                           141.3,
		"CTCSS 12 Hz":                             0, // not a CTCSS tone
		"Mode V/U FM 67.0 PL":                     67,
		"U/V FM CTCSS 67.0Hz":                     67,
		"FM repeater, 67 Hz CTCSS required":       67,
		"V/U FM Transponder CTCSS 67.0 Hz":        67,
		"FM VOICE":                                0,
		"Mode V/U - FM Transponder - Beacon":      0,
		"1k2 AFSK 1200 baud":                      0,
	}
	for in, want := range map[string]bool{
		"Mode U/V FM Voice (no CTCSS any longer)": true,
		"FM, no tone":                     true,
		"Mode V/U FM Voice CTCSS 67.0 Hz": false,
		"FM VOICE":                        false,
	} {
		if got := NoTone(in); got != want {
			t.Errorf("NoTone(%q) = %v", in, got)
		}
	}
	for in, want := range cases {
		if got := ToneOf(in); got != want {
			t.Errorf("ToneOf(%q) = %v, want %v", in, got, want)
		}
	}
	if d := Designation(store.CatalogSatellite{Name: "FOX-1B", Names: "AO-91, RADFXSAT"}); d != "AO-91" {
		t.Errorf("designation %q", d)
	}
	if d := Designation(store.CatalogSatellite{Name: "LILACSAT 2", Names: "CAS-3H XW-2H"}); d != "CAS-3H" {
		t.Errorf("designation %q", d)
	}
	if n := cleanName("Mode V/U FM - Voice Repeater, CTCSS 67.0 Hz! (crew R2+3)"); n != "Mode V-U FM - Voice Repeater, CTCSS 67.0 Hz (crew R2+3)" {
		t.Errorf("clean %q", n)
	}
	for mode, want := range map[string]string{"FMN": "FM", "AFSK": "FM", "GMSK USP": "FM", "BPSK PMT-A3": "USB", "LoRa": "", "CW": "CW"} {
		if got := radioMode(mode); got != want {
			t.Errorf("radioMode(%q) = %q, want %q", mode, got, want)
		}
	}
	if Workable(store.CatalogTransmitter{UplinkLow: 145_825_000, DownlinkLow: 145_825_000}) != RXOnly {
		t.Error("same-band digipeater must be rx-only on the IC-910")
	}
	if Workable(store.CatalogTransmitter{DownlinkLow: 2_400_000_000}) != "" {
		t.Error("13cm is not an IC-910 band")
	}
}

func TestBeaconsComeAfterTransponders(t *testing.T) {
	up := newUpstream(t)
	s, _ := newService(t, up)
	if _, err := s.SyncCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	rs, _ := s.entry(44909)
	sat, skipped := ToSatellite(rs)
	got := []string{}
	for _, tp := range sat.Transponders {
		got = append(got, tp.Name+"|"+tp.Type+"|"+tp.DownlinkMode+"|"+tp.UplinkBand)
	}
	want := []string{
		"Mode V-U - Transponder|linear_inverting|USB|Sub",
		"Mode U - Beacon|beacon|CW|Sub", // downlink on Main, like the transponder's
		"Mode U|beacon|FM|Sub",          // FSK telemetry over FM
		"Mode U Audio|beacon|USB|Sub",   // BPSK
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("RS-44 channels:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0], "DOKA") {
		t.Fatalf("skipped %v", skipped)
	}
	beacon := sat.Transponders[1]
	if beacon.DownlinkLowHz != 435_605_000 || beacon.UplinkLowHz != 0 || beacon.ToneHz != 0 {
		t.Fatalf("beacon %+v", beacon)
	}

	// AO-7: the 70 cm beacon sits on the band Mode B transmits on (Sub), so it
	// is received on Sub — no band swap when switching to it.
	ao7, _ := s.entry(7530)
	sat, _ = ToSatellite(ao7)
	rx := map[string]string{}
	for _, tp := range sat.Transponders {
		rx[tp.Name] = tp.UplinkBand
	}
	if rx["Mode U TLM Beacon"] != "Main" || rx["Mode U-V (B) TLM Beacon"] != "Sub" {
		t.Fatalf("AO-7 receivers %v", rx)
	}
	for _, tp := range sat.Transponders {
		if strings.Contains(tp.Name, "13 cm") || strings.Contains(tp.Name, "(A)") {
			t.Fatalf("not receivable on the IC-910: %s", tp.Name)
		}
	}
}

// A database from before the starter satellites followed SatNOGS: untouched
// starter entries are adopted at start-up and get all their channels from
// the stored catalog (no network); edited ones are left alone.
func TestStartupAdoptsUntouchedStarterSatellites(t *testing.T) {
	up := newUpstream(t)
	s, st := newService(t, up)
	if _, err := s.SyncCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Turn the clock back: starter entries as "manual", AO-7 edited by hand.
	for _, name := range []string{"ISS", "SO-50", "AO-7"} {
		sat, _ := st.SatelliteByName(name)
		if name == "AO-7" {
			sat.Notes = "my notes"
		}
		if _, err := st.UpdateSatellite(sat.ID, sat); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSource(sat.ID, store.SourceManual); err != nil {
			t.Fatal(err)
		}
	}
	iss, _ := st.SatelliteByName("ISS")
	iss.Transponders = iss.Transponders[:0]
	iss.Transponders = append(iss.Transponders, store.Transponder{Name: "FM repeater", Type: store.TypeFM,
		UplinkLowHz: 145_990_000, DownlinkLowHz: 437_800_000, ToneHz: 67})
	if _, err := st.UpdateSatellite(iss.ID, iss); err != nil {
		t.Fatal(err)
	}
	st.SetSource(iss.ID, store.SourceManual)

	if _, err := New(st, Config{Offline: true}, nil); err != nil { // start-up
		t.Fatal(err)
	}
	iss, _ = st.SatelliteByName("ISS")
	if iss.Source != store.SourceSatnogs {
		t.Fatalf("ISS not adopted: %s", iss.Source)
	}
	names := map[string]uint64{}
	types := map[string]string{}
	count145800 := 0
	for _, tp := range iss.Transponders {
		names[tp.Name] = tp.DownlinkLowHz
		types[tp.Name] = tp.Type
		if tp.DownlinkLowHz == 145_800_000 {
			count145800++
		}
	}
	if names["Mode V APRS"] != 145_825_000 || names["Mode U APRS test"] != 437_825_000 || iss.Transponders[0].Type != store.TypeFM {
		t.Fatalf("ISS channels %v", names)
	}
	// The APRS digipeater is a repeater (simplex on 145.825), not receive only.
	if types["Mode V APRS"] != store.TypeSimplex {
		t.Fatalf("ISS APRS is %s", types["Mode V APRS"])
	}
	// The crew channels (145.800 down, 145.200 / 144.490 up) are half
	// duplex; SSTV on 145.800 adds no listen-only duplicate.
	if count145800 != 2 || types["Mode V-V FM (crew R1)"] != store.TypeSimplex {
		t.Fatalf("145.800 FM listed %d times: %v", count145800, types)
	}
	if _, ok := names["Mode V-V FM (crew R2+3)"]; !ok {
		t.Fatalf("crew channel name lost its '+': %v", names)
	}
	ao7, _ := st.SatelliteByName("AO-7")
	if ao7.Source != store.SourceManual || ao7.Notes != "my notes" {
		t.Fatalf("edited AO-7 touched: %s %q", ao7.Source, ao7.Notes)
	}
}

func TestReimportKeepsHandSetTones(t *testing.T) {
	up := newUpstream(t)
	s, st := newService(t, up)
	if _, err := s.SyncCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	ao91, _, _, err := s.AddToMine(43017, false)
	if err != nil {
		t.Fatal(err)
	}
	// SatNOGS says "no CTCSS any longer" — keep that; but a tone set by hand
	// on a channel SatNOGS is silent about survives a re-import.
	tp := ao91.Transponders[0]
	tp.ToneHz, tp.ToneSource = 67, store.ToneManual
	ao91.Transponders[0] = tp
	if _, err := st.UpdateSatellite(ao91.ID, ao91); err != nil {
		t.Fatal(err)
	}
	again, _, _, err := s.AddToMine(43017, true)
	if err != nil {
		t.Fatal(err)
	}
	if again.Transponders[0].ToneHz != 0 || again.Transponders[0].ToneSource != store.ToneFromSatnogs {
		t.Fatalf("SatNOGS 'no tone' overridden: %+v", again.Transponders[0])
	}
	fresh := []store.Transponder{{Type: store.TypeFM, UplinkLowHz: 1, DownlinkLowHz: 2}}
	keepHandTones(fresh, []store.Transponder{{Type: store.TypeFM, UplinkLowHz: 1, DownlinkLowHz: 2, ToneHz: 141.3, ToneSource: store.ToneManual}})
	if fresh[0].ToneHz != 141.3 || fresh[0].ToneSource != store.ToneManual {
		t.Fatalf("hand tone not kept: %+v", fresh[0])
	}
}
