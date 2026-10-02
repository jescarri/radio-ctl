package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

type env struct {
	ts   *httptest.Server
	rig  *rig.Rig
	fake *transport.FakeRig
}

func newEnv(t *testing.T) *env {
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
	s := New(r, nil, Options{Version: "test", Device: "fake-rig"}, nil)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); r.Close() })
	return &env{ts: ts, rig: r, fake: f}
}

func (e *env) call(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(b) > 0 && b[0] == '{' {
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("%s %s: bad JSON %s", method, path, b)
		}
	}
	return resp.StatusCode, out
}

func (e *env) ok(t *testing.T, method, path, body string) map[string]any {
	t.Helper()
	code, out := e.call(t, method, path, body)
	if code != 200 {
		t.Fatalf("%s %s %s -> %d %v", method, path, body, code, out)
	}
	return out
}

func TestInfoCapsState(t *testing.T) {
	e := newEnv(t)
	if info := e.ok(t, "GET", "/api/v1/info", ""); info["model"] != "IC-910" || info["transmit_enabled"] != false {
		t.Fatalf("info %v", info)
	}
	caps := e.ok(t, "GET", "/api/v1/caps", "")
	if len(caps["ctcss_tones"].([]any)) != 50 {
		t.Fatalf("caps %v", caps)
	}
	st := e.ok(t, "GET", "/api/v1/state?refresh=true", "")
	if st["rptr_offset_hz"].(float64) != 600000 || st["ctcss_hz"].(float64) != 88.5 {
		t.Fatalf("state %v", st)
	}
}

func TestFreqModeTargetBands(t *testing.T) {
	e := newEnv(t)
	// API Main/Sub always mean the two receivers (no Hamlib A/B remap).
	e.ok(t, "PUT", "/api/v1/freq", `{"vfo":"Sub","hz":435200000}`)
	e.ok(t, "PUT", "/api/v1/freq", `{"vfo":"Main","hz":145200000}`)
	if out := e.ok(t, "GET", "/api/v1/freq?vfo=Sub", ""); out["hz"].(float64) != 435200000 {
		t.Fatalf("sub %v", out)
	}
	out := e.ok(t, "PUT", "/api/v1/mode", `{"vfo":"Main","mode":"cw","width_hz":600}`)
	if out["mode"] != "CW" || out["width_hz"].(float64) != 600 {
		t.Fatalf("mode %v", out)
	}
	e.fake.Snapshot(func(f *transport.FakeRig) {
		if f.Bands[1].VFO[f.Bands[1].Cur].Freq != 435_200_000 || f.Bands[0].VFO[f.Bands[0].Cur].Mode != byte(civ.ModeCW) {
			t.Fatal("radio state mismatch")
		}
	})
	if code, out := e.call(t, "PUT", "/api/v1/freq", `{"hz":28000000}`); code != 400 || out["code"] != "EINVAL" {
		t.Fatalf("out of band: %d %v", code, out)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/freq", `{"hz":145000000,"bogus":1}`); code != 400 {
		t.Fatalf("unknown field accepted: %d", code)
	}
}

func TestLevelsFuncsMeters(t *testing.T) {
	e := newEnv(t)
	if out := e.ok(t, "PUT", "/api/v1/levels/af", `{"value":0.5}`); out["value"].(float64) != 0.498039 {
		t.Fatalf("af %v", out)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/levels/AF", `{"value":2}`); code != 400 {
		t.Fatal("out-of-range float level accepted")
	}
	if code, out := e.call(t, "PUT", "/api/v1/levels/STRENGTH", `{"value":1}`); code != 501 || out["code"] != "ENAVAIL" {
		t.Fatalf("read-only level: %d %v", code, out)
	}
	lv := e.ok(t, "GET", "/api/v1/levels", "")
	if lv["KEYSPD"].(float64) != 17 || lv["CWPITCH"].(float64) != 796 {
		t.Fatalf("levels %v", lv)
	}
	e.ok(t, "PUT", "/api/v1/funcs/nb", `{"on":true}`)
	if out := e.ok(t, "GET", "/api/v1/funcs/NB", ""); out["on"] != true {
		t.Fatalf("nb %v", out)
	}
	m := e.ok(t, "GET", "/api/v1/meters", "")
	if m["strength_db"].(float64) != -52 || m["s_units"] != "S0" || m["squelch_open"] != false {
		t.Fatalf("meters %v", m)
	}
}

func TestRepeaterAndTones(t *testing.T) {
	e := newEnv(t)
	e.ok(t, "PUT", "/api/v1/repeater", `{"shift":"+","offset_hz":5000000,"tone_hz":100.0,"tone_mode":"tsql","tsql_hz":100.0}`)
	out := e.ok(t, "GET", "/api/v1/repeater", "")
	if out["shift"] != "+" || out["offset_hz"].(float64) != 5000000 || out["tone_mode"] != "tsql" || out["tone_hz"].(float64) != 100 {
		t.Fatalf("repeater %v", out)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/repeater", `{"tone_hz":88.6}`); code != 400 {
		t.Fatal("non-standard tone accepted")
	}
}

func TestPTTRefusedAndNeverSent(t *testing.T) {
	e := newEnv(t)
	code, out := e.call(t, "PUT", "/api/v1/ptt", `{"on":true}`)
	if code != 409 || out["code"] != "ERJCTED" {
		t.Fatalf("ptt: %d %v", code, out)
	}
	code, _ = e.call(t, "POST", "/api/v1/civ", `{"frame":"FE FE 60 E0 1C 00 01 FD"}`)
	if code != 409 {
		t.Fatalf("raw ptt: %d", code)
	}
	if out := e.ok(t, "GET", "/api/v1/ptt", ""); out["on"] != false {
		t.Fatalf("ptt state %v", out)
	}
	e.fake.Snapshot(func(f *transport.FakeRig) {
		for _, fr := range f.Received {
			if len(fr) == 8 && fr[4] == civ.C_CTL_PTT {
				t.Fatalf("PTT write reached the radio: % x", fr)
			}
		}
	})
}

func TestRawCIVRead(t *testing.T) {
	e := newEnv(t)
	if out := e.ok(t, "POST", "/api/v1/civ", `{"frame":"FE FE 60 E0 19 00 FD"}`); out["reply"] != "FE FE E0 60 19 00 60 FD" {
		t.Fatalf("reply %v", out)
	}
}

func TestMemoryEndpoints(t *testing.T) {
	e := newEnv(t)
	e.ok(t, "PUT", "/api/v1/memory/3", "")
	if code, _ := e.call(t, "DELETE", "/api/v1/memory/3", ""); code != 400 {
		t.Fatal("clear without confirm accepted")
	}
	e.ok(t, "PUT", "/api/v1/freq", `{"hz":145600000}`)
	e.ok(t, "POST", "/api/v1/memory/3/recall", "")
	if out := e.ok(t, "GET", "/api/v1/freq", ""); out["hz"].(float64) != 146940000 {
		t.Fatalf("recall %v", out)
	}
	e.ok(t, "DELETE", "/api/v1/memory/3?confirm=true", "")
	if code, _ := e.call(t, "PUT", "/api/v1/memory/200", ""); code != 400 {
		t.Fatal("bad channel accepted")
	}
}

func TestSplitAndSatellite(t *testing.T) {
	e := newEnv(t)
	out := e.ok(t, "PUT", "/api/v1/split", `{"on":true,"tx_vfo":"Sub"}`)
	if out["sat_mode"] != true {
		t.Fatalf("split Main/Sub should enable satellite mode: %v", out)
	}
	out = e.ok(t, "PUT", "/api/v1/satellite", `{"uplink_hz":145990000,"uplink_mode":"FM","uplink_tone_hz":67.0,"downlink_hz":437800000,"downlink_mode":"FM"}`)
	if len(out["steps"].([]any)) < 6 {
		t.Fatalf("steps %v", out)
	}
	sat := e.ok(t, "GET", "/api/v1/satellite", "")
	if sat["sat_mode"] != true {
		t.Fatalf("satellite %v", sat)
	}
}

func TestPresetsCRUDAndApply(t *testing.T) {
	e := newEnv(t)
	code, _ := e.call(t, "GET", "/api/v1/presets", "")
	if code != 200 {
		t.Fatal("list failed")
	}
	body := `{"name":"club","kind":"repeater","repeater":{"output_hz":147120000,"shift":"+","offset_hz":600000,"tone_mode":"tone","tone_hz":100.0}}`
	e.ok(t, "PUT", "/api/v1/presets/club", body)
	out := e.ok(t, "POST", "/api/v1/presets/club/apply", "")
	if out["applied"] != "club" {
		t.Fatalf("apply %v", out)
	}
	if f := e.fake.Current(); f.Freq != 147_120_000 {
		t.Fatalf("radio %+v", f)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/presets/bad", `{"name":"bad","kind":"simplex","simplex":{"freq_hz":1,"mode":"FM"}}`); code != 400 {
		t.Fatal("invalid preset accepted")
	}
	if code, _ := e.call(t, "POST", "/api/v1/presets/nope/apply", ""); code != 404 {
		t.Fatal("missing preset applied")
	}
	e.ok(t, "DELETE", "/api/v1/presets/club", "")
}

func TestErrorMapping(t *testing.T) {
	e := newEnv(t)
	// The IC-910 NAKs a tuning step it does not know; unknown AGC names are 400.
	if code, out := e.call(t, "PUT", "/api/v1/tuning-step", `{"hz":7}`); code != 400 || out["hamlib"].(float64) != -1 {
		t.Fatalf("ts: %d %v", code, out)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/agc", `{"value":"TURBO"}`); code != 400 {
		t.Fatal("bad agc accepted")
	}
	e.ok(t, "PUT", "/api/v1/agc", `{"value":"slow"}`)
	e.ok(t, "PUT", "/api/v1/rit", `{"select":"on"}`)
	if out := e.ok(t, "GET", "/api/v1/rit", ""); out["select"] != "on" {
		t.Fatalf("rit %v", out)
	}
}

// --- WebSocket ---------------------------------------------------------------------

func dialWS(t *testing.T, e *env) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func readUntil(t *testing.T, c *websocket.Conn, match func(m map[string]any) bool) map[string]any {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, b, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		if match(m) {
			return m
		}
	}
}

func TestWebSocketHelloEventsAndRPC(t *testing.T) {
	e := newEnv(t)
	c := dialWS(t, e)
	hello := readUntil(t, c, func(m map[string]any) bool { return m["type"] == "hello" })
	if hello["data"].(map[string]any)["state"] == nil {
		t.Fatal("hello without state")
	}

	// A REST change is pushed as an event.
	e.ok(t, "PUT", "/api/v1/freq", `{"hz":145500000}`)
	ev := readUntil(t, c, func(m map[string]any) bool {
		return m["type"] == "event" && m["data"].(map[string]any)["kind"] == "freq"
	})
	if ev["data"].(map[string]any)["hz"].(float64) != 145500000 {
		t.Fatalf("event %v", ev)
	}

	// Front-panel tuning (a transceive broadcast) is pushed too.
	e.fake.TurnDial(146_520_000)
	ev = readUntil(t, c, func(m map[string]any) bool {
		d, _ := m["data"].(map[string]any)
		return m["type"] == "event" && d["source"] == "radio"
	})
	if ev["data"].(map[string]any)["hz"].(float64) != 146520000 {
		t.Fatalf("radio event %v", ev)
	}

	// RPC over the socket uses the REST handlers.
	req, _ := json.Marshal(map[string]any{"type": "request", "id": 7, "method": "PUT", "path": "/api/v1/mode", "body": map[string]any{"mode": "USB"}})
	c.WriteMessage(websocket.TextMessage, req)
	resp := readUntil(t, c, func(m map[string]any) bool { return m["type"] == "response" })
	if resp["id"].(float64) != 7 || resp["status"].(float64) != 200 || resp["body"].(map[string]any)["mode"] != "USB" {
		t.Fatalf("rpc %v", resp)
	}
	req, _ = json.Marshal(map[string]any{"type": "request", "id": "x", "method": "PUT", "path": "/api/v1/ptt", "body": map[string]any{"on": true}})
	c.WriteMessage(websocket.TextMessage, req)
	resp = readUntil(t, c, func(m map[string]any) bool { return m["type"] == "response" })
	if resp["status"].(float64) != 409 {
		t.Fatalf("ptt over ws %v", resp)
	}
	c.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping"}`))
	readUntil(t, c, func(m map[string]any) bool { return m["type"] == "pong" })
	// Malformed requests get a 400 and never take the daemon down.
	for _, bad := range []string{
		`{"type":"request","path":"/ws"}`,
		`{"type":"request","method":"GE T","path":"/api/v1/freq"}`,
		`{"type":"request","path":"/api/v1/%zz"}`,
		`{"type":"request","path":"/api/\u0000"}`,
		`not json`,
	} {
		c.WriteMessage(websocket.TextMessage, []byte(bad))
		resp = readUntil(t, c, func(m map[string]any) bool { return m["type"] == "response" })
		if resp["status"].(float64) != 400 {
			t.Fatalf("%s: %v", bad, resp)
		}
	}
	e.ok(t, "GET", "/api/v1/info", "") // still alive
}

func TestSUnits(t *testing.T) {
	for db, want := range map[int]string{0: "S9", 20: "S9+20", -6: "S8", -54: "S0", -60: "S0", -30: "S4"} {
		if got := sUnits(db); got != want {
			t.Errorf("sUnits(%d) = %s, want %s", db, got, want)
		}
	}
}
