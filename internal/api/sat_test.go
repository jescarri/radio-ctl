package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/satdb"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// newSatEnv is newEnv with a satellite service synced from recorded SatNOGS
// and CelesTrak responses served locally.
func newSatEnv(t *testing.T, readOnly bool) *env {
	t.Helper()
	read := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	sats, txs, tle := read("../satdb/testdata/satellites.json"), read("../satdb/testdata/transmitters.json"),
		read("../orbit/testdata/amateur.tle")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/satellites/":
			w.Write(sats)
		case r.URL.Path == "/api/transmitters/":
			w.Write(txs)
		case r.URL.Query().Get("GROUP") == "amateur":
			w.Write(tle)
		default:
			w.Write([]byte("No GP data found"))
		}
	}))
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Guard: transport.NoTransmitGuard, Timeout: 300 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Open(false); err != nil {
		t.Fatal(err)
	}
	st, _, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Seed(); err != nil {
		t.Fatal(err)
	}
	sd, err := satdb.New(st, satdb.Config{SatnogsURL: up.URL, CelestrakURL: up.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(r, st, Options{Version: "test", Device: "fake-rig", Sats: sd, ReadOnly: readOnly}, nil)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); up.Close(); r.Close(); st.Close() })
	return &env{ts: ts, rig: r, fake: f}
}

func TestStationAPI(t *testing.T) {
	e := newSatEnv(t, false)
	if code, out := e.call(t, "GET", "/api/v1/station", ""); code != 409 || out["code"] != "ENOSTATION" {
		t.Fatalf("no station: %d %v", code, out)
	}
	// Grid only → centre of the square.
	st := e.ok(t, "PUT", "/api/v1/station", `{"grid":"EK09kk","alt_m":2240,"min_el":10,"source":"grid"}`)
	if st["grid"] != "EK09kk" || st["lat"].(float64) < 19.4 || st["lat"].(float64) > 19.46 {
		t.Fatalf("grid station %v", st)
	}
	st = e.ok(t, "PUT", "/api/v1/station", `{"lat":19.4326,"lon":-99.1332,"alt_m":2240,"min_el":5,"source":"browser"}`)
	if st["grid"] != "EK09kk" || st["source"] != "browser" {
		t.Fatalf("station %v", st)
	}
	for _, bad := range []string{`{"lat":95,"lon":0}`, `{"grid":"ZZ00"}`, `{"lat":1,"lon":1,"min_el":95}`, `{"lat":1,"lon":1,"source":"gps"}`} {
		if code, _ := e.call(t, "PUT", "/api/v1/station", bad); code != 400 {
			t.Errorf("%s accepted (%d)", bad, code)
		}
	}
	if got := e.ok(t, "GET", "/api/v1/station", ""); got["min_el"].(float64) != 5 {
		t.Fatalf("stored %v", got)
	}
}

func TestCatalogSyncFilterAddAPI(t *testing.T) {
	e := newSatEnv(t, false)
	out := e.ok(t, "POST", "/api/v1/catalog/sync", "")
	if res := out["results"].([]any); len(res) != 2 {
		t.Fatalf("sync %v", out)
	}
	status := e.ok(t, "GET", "/api/v1/catalog/status", "")
	if status["satellites"].(float64) != 7 || status["tles"].(float64) != 6 {
		t.Fatalf("status %v", status)
	}
	// IC-910 quick filter (XW-2H counts: its APRS digi is worked simplex).
	list := e.ok(t, "GET", "/api/v1/catalog?ic910=1&alive=1", "")
	if list["total"].(float64) != 7 {
		t.Fatalf("ic910 filter: %v", list["total"])
	}
	first := list["satellites"].([]any)[0].(map[string]any)
	if first["ic910"] != "duplex" || first["has_tle"] != true {
		t.Fatalf("entry %v", first)
	}
	if out := e.ok(t, "GET", "/api/v1/catalog?mode=ssb&type=Transponder&alive=1", ""); out["total"].(float64) != 2 {
		t.Fatalf("ssb transponders %v", out["total"])
	}
	if code, _ := e.call(t, "GET", "/api/v1/catalog?mode=am", ""); code != 400 {
		t.Fatal("bad mode accepted")
	}
	prev := e.ok(t, "GET", "/api/v1/catalog/44909/channels", "")
	if chans := prev["transponders"].([]any); len(chans) != 4 || chans[1].(map[string]any)["type"] != "beacon" {
		t.Fatalf("RS-44 channel preview %v", prev)
	}
	ao91 := e.ok(t, "GET", "/api/v1/catalog/43017", "")
	if ao91["designation"] != "AO-91" || ao91["my_id"] != nil {
		t.Fatalf("AO-91 %v", ao91)
	}
	code, added := e.call(t, "POST", "/api/v1/catalog/43017/add", "")
	if code != 201 || added["created"] != true {
		t.Fatalf("add: %d %v", code, added)
	}
	sat := added["satellite"].(map[string]any)
	if sat["name"] != "AO-91" || sat["source"] != "satnogs" {
		t.Fatalf("added %v", sat)
	}
	if code, out := e.call(t, "POST", "/api/v1/catalog/43017/add", ""); code != 409 || out["code"] != "EEXIST" {
		t.Fatalf("re-add: %d %v", code, out)
	}
	if code, _ := e.call(t, "POST", "/api/v1/catalog/43017/add?replace=1", ""); code != 200 {
		t.Fatalf("replace: %d", code)
	}
	// XW-2H: its FM transponder is dead; the APRS digipeater is same-band, so
	// it comes in as a simplex (half-duplex) channel, the rest receive only.
	code, xw := e.call(t, "POST", "/api/v1/catalog/40908/add", "")
	if code != 201 {
		t.Fatalf("listen-only satellite: %d %v", code, xw)
	}
	tps := xw["satellite"].(map[string]any)["transponders"].([]any)
	modes := map[string]string{}
	for _, tp := range tps {
		tp := tp.(map[string]any)
		want := "beacon"
		if tp["name"] == "APRS Digipeater" {
			want = "simplex"
		}
		if tp["type"] != want {
			t.Fatalf("XW-2H: %v is not %s", tp, want)
		}
		modes[tp["name"].(string)] = tp["downlink_mode"].(string)
	}
	if modes["CW Beacon"] != "CW" || modes["APRS Digipeater"] != "FM" || modes["BPSK Telemetry"] != "USB" {
		t.Fatalf("XW-2H channels %v", modes)
	}
	if code, _ := e.call(t, "GET", "/api/v1/catalog/1", ""); code != 404 {
		t.Fatal("unknown norad")
	}
	// Editing a SatNOGS satellite takes it out of automatic updates and keeps
	// its favourite flag when the field is omitted.
	id := int(sat["id"].(float64))
	e.ok(t, "PUT", "/api/v1/satellites/"+strconv.Itoa(id)+"/favorite", `{"favorite":true}`)
	body := `{"name":"AO-91","norad_id":43017,"transponders":[{"name":"FM","uplink_low_hz":435250000,"downlink_low_hz":145960000}]}`
	upd := e.ok(t, "PUT", "/api/v1/satellites/"+strconv.Itoa(id), body)
	if upd["source"] != "edited" || upd["favorite"] != true {
		t.Fatalf("after edit %v", upd)
	}
}

// satIDs returns the id of a stored satellite and of its first transponder.
func (e *env) satIDs(t *testing.T, name string) (string, string) {
	t.Helper()
	resp, err := http.Get(e.ts.URL + "/api/v1/satellites")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sats []store.Satellite
	if err := json.NewDecoder(resp.Body).Decode(&sats); err != nil {
		t.Fatal(err)
	}
	for _, s := range sats {
		if s.Name == name {
			return strconv.FormatInt(s.ID, 10), strconv.FormatInt(s.Transponders[0].ID, 10)
		}
	}
	t.Fatalf("no satellite %q", name)
	return "", ""
}

func TestTLEAPI(t *testing.T) {
	e := newSatEnv(t, false)
	if code, out := e.call(t, "GET", "/api/v1/tle/25544", ""); code != 409 || out["code"] != "ENOTLE" {
		t.Fatalf("%d %v", code, out)
	}
	b, _ := os.ReadFile("../orbit/testdata/amateur.tle")
	lines := strings.Split(string(b), "\n")
	var iss string
	for i, l := range lines {
		if strings.HasPrefix(l, "1 25544") {
			iss = strings.Join(lines[i-1:i+2], "\n")
		}
	}
	out := e.ok(t, "PUT", "/api/v1/tle", iss)
	if out["norad_id"].(float64) != 25544 || out["source"] != "manual" {
		t.Fatalf("put %v", out)
	}
	if out := e.ok(t, "PUT", "/api/v1/tle", `{"tle":`+jsonString(iss)+`}`); out["norad_id"].(float64) != 25544 {
		t.Fatalf("json put %v", out)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/tle", "1 25544 garbage"); code != 400 {
		t.Fatal("garbage TLE accepted")
	}
	e.ok(t, "GET", "/api/v1/tle/25544", "")
	if code, _ := e.call(t, "DELETE", "/api/v1/tle/25544", ""); code != 204 {
		t.Fatal("delete")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestPassesPositionsOrbitAPI(t *testing.T) {
	e := newSatEnv(t, false)
	if code, out := e.call(t, "GET", "/api/v1/passes", ""); code != 409 || out["code"] != "ENOSTATION" {
		t.Fatalf("no station: %d %v", code, out)
	}
	e.ok(t, "PUT", "/api/v1/station", `{"lat":19.4326,"lon":-99.1332,"alt_m":2240}`)
	e.ok(t, "POST", "/api/v1/catalog/sync?what=tle", "")

	out := e.ok(t, "GET", "/api/v1/passes?hours=24", "")
	passes := out["passes"].([]any)
	if len(passes) < 8 {
		t.Fatalf("only %d passes for 4 satellites in 24 h", len(passes))
	}
	prev := ""
	seen := map[string]bool{}
	for _, p := range passes {
		p := p.(map[string]any)
		if aos := p["aos"].(string); aos < prev {
			t.Fatal("passes not sorted by AOS")
		} else {
			prev = aos
		}
		seen[p["satellite"].(string)] = true
		if p["satellite_id"] == nil || p["max_el"].(float64) <= 0 {
			t.Fatalf("pass %v", p)
		}
	}
	if !seen["ISS"] || !seen["RS-44"] {
		t.Fatalf("satellites %v", seen)
	}
	high := e.ok(t, "GET", "/api/v1/passes?hours=24&min_el=30", "")["passes"].([]any)
	if len(high) >= len(passes) {
		t.Fatal("min_el filter")
	}
	one := e.ok(t, "GET", "/api/v1/passes?norad=25544", "")["passes"].([]any)
	for _, p := range one {
		if p.(map[string]any)["norad_id"].(float64) != 25544 {
			t.Fatal("norad filter")
		}
	}
	if code, _ := e.call(t, "GET", "/api/v1/passes?hours=100", ""); code != 400 {
		t.Fatal("hours limit")
	}

	pos := e.ok(t, "GET", "/api/v1/positions", "")["positions"].([]any)
	if len(pos) != 4 {
		t.Fatalf("positions %d", len(pos))
	}
	p0 := pos[0].(map[string]any)
	if p0["footprint_deg"].(float64) < 15 || p0["look"].(map[string]any)["alt_km"].(float64) < 300 {
		t.Fatalf("position %v", p0)
	}

	orb := e.ok(t, "GET", "/api/v1/orbit/44909", "")
	if orb["satellite"] != "RS-44" || orb["next_pass"] == nil || len(orb["doppler"].([]any)) != 1 || orb["period_min"].(float64) < 100 {
		t.Fatalf("orbit %v", orb)
	}
	d := orb["doppler"].([]any)[0].(map[string]any)
	// Doppler at 70 cm is at most ~±11 kHz for LEO.
	if s := d["downlink_shift_hz"].(float64); s < -12000 || s > 12000 {
		t.Fatalf("doppler %v", d)
	}
	track := e.ok(t, "GET", "/api/v1/orbit/25544/track", "")
	if n := len(track["points"].([]any)); n < 180 || n > 250 {
		t.Fatalf("one ISS orbit at 30 s: %d points", n)
	}
	pass := e.ok(t, "GET", "/api/v1/orbit/25544/track?pass=1", "")
	if pass["pass"] == nil || len(pass["points"].([]any)) < 10 {
		t.Fatalf("pass track %v", pass["pass"])
	}
	if code, _ := e.call(t, "GET", "/api/v1/orbit/25544/track?step=0s", ""); code != 400 {
		t.Fatal("bad step")
	}
	if code, out := e.call(t, "GET", "/api/v1/orbit/99999", ""); code != 409 || out["code"] != "ENOTLE" {
		t.Fatalf("no TLE: %d %v", code, out)
	}
}

func TestTrackingAPI(t *testing.T) {
	e := newSatEnv(t, false)
	e.ok(t, "PUT", "/api/v1/station", `{"lat":19.4326,"lon":-99.1332,"alt_m":2240}`)
	if st := e.ok(t, "GET", "/api/v1/tracking", ""); st["state"] != "idle" {
		t.Fatalf("%v", st)
	}
	sid, tid := e.satIDs(t, "RS-44")
	start := `{"satellite_id":` + sid + `,"transponder_id":` + tid + `}`
	code, out := e.call(t, "POST", "/api/v1/tracking", start)
	if code != 409 || out["code"] != "ENOTLE" {
		t.Fatalf("start without elements: %d %v", code, out)
	}
	e.ok(t, "POST", "/api/v1/catalog/sync?what=tle", "")

	// Live pushes over the WebSocket.
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var hello map[string]any
	ws.ReadJSON(&hello)
	if hello["data"].(map[string]any)["tracking"] == nil {
		t.Fatal("hello lacks tracking status")
	}

	st := e.ok(t, "POST", "/api/v1/tracking", start)
	if st["satellite"] != "RS-44" || (st["state"] != "tracking" && st["state"] != "waiting") {
		t.Fatalf("start %v", st)
	}
	down := uint64(st["downlink_hz"].(float64))
	var main uint64
	e.fake.Snapshot(func(f *transport.FakeRig) { b := f.Bands[0]; main = b.VFO[b.Cur].Freq })
	if main != down {
		t.Fatalf("radio main %d, tracker downlink %d", main, down)
	}
	ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var m map[string]any
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal("no tracking push:", err)
		}
		if m["type"] == "tracking" {
			break
		}
	}
	st = e.ok(t, "PUT", "/api/v1/tracking", `{"downlink_hz":435620000}`)
	if st["downlink_sat_hz"].(float64) != 435_620_000 || st["uplink_sat_hz"].(float64) != 145_985_000 {
		t.Fatalf("tune %v", st)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/tracking", `{}`); code != 400 {
		t.Fatal("tune without frequency")
	}
	if code, _ := e.call(t, "POST", "/api/v1/tracking/resume", ""); code != 400 {
		t.Fatal("resume while tracking")
	}
	if st := e.ok(t, "POST", "/api/v1/tracking/sync", ""); st["state"] == "paused" || st["state"] == "idle" {
		t.Fatalf("sync %v", st)
	}
	if st := e.ok(t, "DELETE", "/api/v1/tracking", ""); st["state"] != "idle" {
		t.Fatalf("stop %v", st)
	}
	if code, out := e.call(t, "POST", "/api/v1/tracking/sync", ""); code != 409 || out["code"] != "ENOTRACK" {
		t.Fatalf("sync while idle: %d %v", code, out)
	}
	if code, out := e.call(t, "PUT", "/api/v1/tracking", `{"downlink_hz":435620000}`); code != 409 || out["code"] != "ENOTRACK" {
		t.Fatalf("tune while idle: %d %v", code, out)
	}
	var ptt bool
	e.fake.Snapshot(func(f *transport.FakeRig) { ptt = f.PTT })
	if ptt {
		t.Fatal("PTT")
	}
}

func TestTrackingReadOnlySimulates(t *testing.T) {
	e := newSatEnv(t, true)
	e.ok(t, "PUT", "/api/v1/station", `{"lat":19.4326,"lon":-99.1332,"alt_m":2240}`)
	e.ok(t, "POST", "/api/v1/catalog/sync?what=tle", "")
	var before uint64
	e.fake.Snapshot(func(f *transport.FakeRig) { b := f.Bands[0]; before = b.VFO[b.Cur].Freq })
	sid, tid := e.satIDs(t, "RS-44")
	st := e.ok(t, "POST", "/api/v1/tracking", `{"satellite_id":`+sid+`,"transponder_id":`+tid+`}`)
	if st["simulate"] != true || st["downlink_hz"].(float64) == 0 {
		t.Fatalf("%v", st)
	}
	var after uint64
	var sat bool
	e.fake.Snapshot(func(f *transport.FakeRig) { b := f.Bands[0]; after = b.VFO[b.Cur].Freq; sat = f.SatMode })
	if after != before || sat {
		t.Fatal("simulated tracking changed the radio")
	}
}

func TestToneEditMarksSatelliteEdited(t *testing.T) {
	e := newSatEnv(t, false)
	e.ok(t, "POST", "/api/v1/catalog/sync?what=catalog", "")
	code, out := e.call(t, "POST", "/api/v1/catalog/43017/add", "")
	if code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	sat := out["satellite"].(map[string]any)
	tp := sat["transponders"].([]any)[0].(map[string]any)
	if tp["tone_source"] != "satnogs" || tp["tone_hz"] != nil {
		t.Fatalf("AO-91 from SatNOGS: %v", tp)
	}
	tp["tone_hz"] = 67.0
	delete(tp, "tone_source")
	body, _ := json.Marshal(tp)
	path := "/api/v1/satellites/" + strconv.Itoa(int(sat["id"].(float64))) + "/transponders/" + strconv.Itoa(int(tp["id"].(float64)))
	upd := e.ok(t, "PUT", path, string(body))
	got := upd["transponders"].([]any)[0].(map[string]any)
	if upd["source"] != "edited" || got["tone_source"] != "manual" || got["tone_hz"].(float64) != 67 {
		t.Fatalf("after tone edit: source %v, %v", upd["source"], got)
	}
}
