package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// newTestServer builds an API Server over a FakeRig-backed Rig.
func newTestServer(t *testing.T, policy rig.PTTPolicy) (*httptest.Server, *rig.Rig) {
	t.Helper()
	fr := transport.NewFakeRig()
	r, err := rig.New(rig.Config{Transport: fr, PTTPolicy: policy})
	if err != nil {
		t.Fatalf("rig.New: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	srv := New(r, r.Bus(), nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, r
}

func do(t *testing.T, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAPIHealthzAndState(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTAllow)

	code, body := do(t, http.MethodGet, ts.URL+"/healthz", nil)
	if code != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("healthz = %d %v", code, body)
	}

	code, st := do(t, http.MethodGet, ts.URL+"/api/v1/state", nil)
	if code != http.StatusOK {
		t.Fatalf("state = %d %v", code, st)
	}
	for _, key := range []string{"vfo", "freq_hz", "mode", "passband", "split", "ptt", "dcd", "mem", "meters", "bandscope"} {
		if _, ok := st[key]; !ok {
			t.Fatalf("state missing key %q: %v", key, st)
		}
	}
}

func TestAPISetGetFreq(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTAllow)

	code, body := do(t, http.MethodPost, ts.URL+"/api/v1/freq", map[string]any{"hz": 146000000})
	if code != http.StatusOK || body["hz"] != float64(146000000) {
		t.Fatalf("set_freq = %d %v", code, body)
	}
	code, body = do(t, http.MethodGet, ts.URL+"/api/v1/freq?bank=MAIN", nil)
	if code != http.StatusOK || body["hz"] != float64(146000000) {
		t.Fatalf("get_freq = %d %v", code, body)
	}
}

func TestAPIMode(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTAllow)

	code, body := do(t, http.MethodPost, ts.URL+"/api/v1/mode", map[string]any{"mode": "USB"})
	if code != http.StatusOK || body["mode"] != "USB" {
		t.Fatalf("set_mode = %d %v", code, body)
	}
	code, body = do(t, http.MethodGet, ts.URL+"/api/v1/mode", nil)
	if code != http.StatusOK || body["mode"] != "USB" {
		t.Fatalf("get_mode = %d %v", code, body)
	}
	// Unknown mode -> 400.
	code, _ = do(t, http.MethodPost, ts.URL+"/api/v1/mode", map[string]any{"mode": "NOPE"})
	if code != http.StatusBadRequest {
		t.Fatalf("set_mode NOPE = %d, want 400", code)
	}
}

func TestAPIPTTBlocked(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTBlock)

	code, body := do(t, http.MethodPost, ts.URL+"/api/v1/ptt", map[string]any{"on": true})
	if code != http.StatusBadGateway {
		t.Fatalf("blocked PTT = %d, want 502: %v", code, body)
	}
	if !strings.Contains(body["error"].(string), "PTT") {
		t.Fatalf("blocked PTT error should mention PTT: %v", body)
	}
}

func TestAPIMetersAndBandscope(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTAllow)

	code, body := do(t, http.MethodGet, ts.URL+"/api/v1/meters", nil)
	if code != http.StatusOK {
		t.Fatalf("meters = %d %v", code, body)
	}
	for _, key := range []string{"s_meter_sql", "swr", "alc", "comp"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("meters missing %q: %v", key, body)
		}
	}

	code, body = do(t, http.MethodPost, ts.URL+"/api/v1/bandscope", map[string]any{"on": true, "sweep_sec": 5})
	if code != http.StatusOK || body["on"] != true {
		t.Fatalf("set_bandscope = %d %v", code, body)
	}
	if body["sweep_sec"] != float64(5) {
		t.Fatalf("set_bandscope sweep_sec = %v, want 5", body["sweep_sec"])
	}
	code, body = do(t, http.MethodGet, ts.URL+"/api/v1/bandscope", nil)
	if code != http.StatusOK || body["on"] != true {
		t.Fatalf("get_bandscope = %d %v", code, body)
	}
	if _, ok := body["note"]; !ok {
		t.Fatalf("bandscope should include the no-waterfall note: %v", body)
	}
}

func TestAPISatellitePair(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTAllow)

	// Configure an uplink/downlink pair.
	code, body := do(t, http.MethodPost, ts.URL+"/api/v1/satellite", map[string]any{
		"downlink_hz": 145120000, "down_mode": "USB",
		"uplink_hz":   435175000, "up_mode":   "FM",
	})
	if code != http.StatusOK {
		t.Fatalf("set_satellite = %d %v", code, body)
	}

	// Read it back.
	code, st := do(t, http.MethodGet, ts.URL+"/api/v1/satellite", nil)
	if code != http.StatusOK {
		t.Fatalf("get_satellite = %d %v", code, st)
	}
	if st["sat_mode"] != true {
		t.Fatalf("sat_mode = %v, want true", st["sat_mode"])
	}
	if st["downlink_hz"] != float64(145120000) || st["uplink_hz"] != float64(435175000) {
		t.Fatalf("satellite pair = %v", st)
	}

	// Incomplete pair (missing uplink) -> 502 (rig rejects).
	if code, _ := do(t, http.MethodPost, ts.URL+"/api/v1/satellite", map[string]any{"downlink_hz": 145000000}); code != http.StatusBadGateway {
		t.Fatalf("incomplete pair = %d, want 502", code)
	}
}

// TestWSHelloAndEvent verifies the WebSocket hub sends an initial state hello and
// then streams a state-change event when freq is set over REST.
func TestWSHelloAndEvent(t *testing.T) {
	ts, r := newTestServer(t, rig.PTTAllow)

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	dialer := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	conn, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close()

	// Initial hello: type "state".
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("ws read hello: %v", err)
	}
	var hello wsMessage
	if jerr := json.Unmarshal(raw, &hello); jerr != nil {
		t.Fatalf("ws hello unmarshal: %v", jerr)
	}
	if hello.Type != "state" {
		t.Fatalf("ws hello type = %q, want state", hello.Type)
	}

	// Trigger a state-change event over REST.
	if err := r.SetFreq(rig.VFOMain, 435000000); err != nil {
		t.Fatalf("SetFreq: %v", err)
	}

	// The hub should broadcast an "event" frame shortly after.
	var got wsMessage
	for i := 0; i < 20; i++ {
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		_, raw, rerr := conn.ReadMessage()
		if rerr != nil {
			continue // no frame yet this window
		}
		if jerr := json.Unmarshal(raw, &got); jerr == nil && got.Type == "event" {
			return
		}
	}
	t.Fatalf("did not receive a ws event frame after SetFreq")
}

// TestMeterPollingStreamsWS verifies the D7/D9 background poller streams meter
// events to a connected WebSocket client.
func TestMeterPollingStreamsWS(t *testing.T) {
	fr := transport.NewFakeRig()
	r, err := rig.New(rig.Config{Transport: fr})
	if err != nil {
		t.Fatalf("rig.New: %v", err)
	}
	defer r.Close()

	srv := New(r, r.Bus(), nil)
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Fast poll interval for the test.
	srv.StartMeterPolling(30 * time.Millisecond)

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 3 * time.Second}).Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close()

	// Skip the initial state hello, then look for a meter event frame.
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	gotEvent := false
	for i := 0; i < 40 && !gotEvent; i++ {
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, raw, rerr := conn.ReadMessage()
		if rerr != nil {
			continue
		}
		var msg wsMessage
		if json.Unmarshal(raw, &msg) == nil && msg.Type == "event" {
			gotEvent = true
		}
	}
	if !gotEvent {
		t.Fatal("no meter event streamed to WS within timeout")
	}
}

// TestAPIMemoryManager pins the D4/D10 memory endpoints: list, import, and
// confirmed clear (unconfirmed clear is rejected).
func TestAPIMemoryManager(t *testing.T) {
	ts, _ := newTestServer(t, rig.PTTAllow)

	// Import two channels.
	importBody := `[{"channel":3,"freq_hz":145230000,"mode":"USB"},{"channel":7,"freq_hz":435175000,"mode":"FM"}]`
	code, body := doRaw(t, http.MethodPost, ts.URL+"/api/v1/memory", importBody)
	if code != http.StatusOK {
		t.Fatalf("import = %d %v", code, body)
	}

	// List them back.
	code, body = do(t, http.MethodGet, ts.URL+"/api/v1/memory", nil)
	if code != http.StatusOK {
		t.Fatalf("list = %d %v", code, body)
	}
	chans, ok := body["channels"].([]any)
	if !ok || len(chans) == 0 {
		t.Fatalf("memory list should have channels: %v", body)
	}

	// Unconfirmed clear is rejected.
	code, body = do(t, http.MethodDelete, ts.URL+"/api/v1/memory?channel=3", nil)
	if code != http.StatusBadRequest {
		t.Fatalf("unconfirmed clear = %d, want 400: %v", code, body)
	}

	// Confirmed clear succeeds.
	code, body = do(t, http.MethodDelete, ts.URL+"/api/v1/memory?channel=3&confirm=true", nil)
	if code != http.StatusOK {
		t.Fatalf("confirmed clear = %d %v", code, body)
	}
}

// doRaw is like do but sends a raw string body.
func doRaw(t *testing.T, method, url, rawBody string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(rawBody))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}
