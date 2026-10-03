package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rtc"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// newAudioEnv runs the API with a synthetic hub, the arbiter and WebRTC,
// all over FakeRig (transmit "enabled" on the emulator only).
func newAudioEnv(t *testing.T) *env {
	t.Helper()
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Timeout: 300 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link, AllowTransmit: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Open(false); err != nil {
		t.Fatal(err)
	}
	hub := audio.New(audio.Config{
		OpenCapture:  func() (audio.Source, error) { return &audio.FakeSource{}, nil },
		OpenPlayback: func() (audio.Sink, error) { return &audio.NullSink{}, nil },
	})
	ctx, cancel := context.WithCancel(context.Background())
	go hub.Run(ctx)
	st, _, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	arb := txarb.New(txarb.Config{Rig: r, Player: hub.Player(), Callsign: st.Callsign})
	srv, err := rtc.NewServer(rtc.Config{UDP: "127.0.0.1:0", Hub: hub, Arbiter: arb})
	if err != nil {
		t.Fatal(err)
	}
	s := New(r, st, Options{Version: "test", Device: "fake-rig", EnforceOrigin: true, AllowedOrigins: []string{"https://ok.example"},
		Audio: hub, TX: arb, RTC: srv}, nil)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); srv.Close(); arb.Close(); cancel(); r.Close() })
	return &env{ts: ts, rig: r, fake: f}
}

func TestAudioDisabled(t *testing.T) {
	e := newEnv(t)
	if a := e.ok(t, "GET", "/api/v1/audio", ""); a["enabled"] != false {
		t.Fatalf("audio %v", a)
	}
	if code, _ := e.call(t, "POST", "/api/v1/audio/session", `{"sdp":"v=0"}`); code != 503 {
		t.Fatalf("session without audio: %d", code)
	}
	if tx := e.ok(t, "GET", "/api/v1/tx", ""); tx["available"] != false {
		t.Fatalf("tx %v", tx)
	}
}

func TestAudioStatusAndGate(t *testing.T) {
	e := newAudioEnv(t)
	a := e.ok(t, "GET", "/api/v1/audio", "")
	if a["enabled"] != true || a["webrtc"] != true {
		t.Fatalf("audio %v", a)
	}
	st := e.ok(t, "PUT", "/api/v1/audio/gate/sub", `{"mode":"open"}`)
	if st["bands"].([]any)[1].(map[string]any)["override"] != "open" {
		t.Fatalf("gate %v", st)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/audio/gate/sub", `{"mode":"closed"}`); code != 400 {
		t.Fatalf("bad mode: %d", code)
	}
	if code, _ := e.call(t, "PUT", "/api/v1/audio/gate/aux", `{"mode":"open"}`); code != 400 {
		t.Fatalf("bad band: %d", code)
	}
	if code, _ := e.call(t, "POST", "/api/v1/audio/session", `{"sdp":"hello"}`); code != 400 {
		t.Fatalf("garbage offer: %d", code)
	}
	if code, _ := e.call(t, "DELETE", "/api/v1/audio/session/nope", ""); code != 404 {
		t.Fatalf("unknown session: %d", code)
	}
}

func TestTXSettings(t *testing.T) {
	e := newAudioEnv(t)
	tx := e.ok(t, "GET", "/api/v1/tx", "")
	if tx["available"] != true || tx["ready"] != false || !strings.Contains(tx["blocked"].(string), "switched off") {
		t.Fatalf("tx %v", tx)
	}
	tx = e.ok(t, "PUT", "/api/v1/tx", `{"enabled":true}`)
	if !strings.Contains(tx["blocked"].(string), "callsign") {
		t.Fatalf("tx %v", tx)
	}
	if code, out := e.call(t, "PUT", "/api/v1/tx", `{"callsign":"not a call"}`); code != 400 {
		t.Fatalf("bad callsign: %d %v", code, out)
	}
	tx = e.ok(t, "PUT", "/api/v1/tx", `{"callsign":"xe1abc"}`)
	if tx["callsign"] != "XE1ABC" || tx["ready"] != true {
		t.Fatalf("tx %v", tx)
	}
	// The PTT REST path still works without a lease (FakeRig only)...
	e.ok(t, "PUT", "/api/v1/ptt", `{"on":false}`)
}

func TestOriginGuard(t *testing.T) {
	e := newAudioEnv(t)
	do := func(origin string) int {
		req, _ := http.NewRequest("PUT", e.ts.URL+"/api/v1/tx", strings.NewReader(`{"enabled":false}`))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := do("http://evil.example"); c != 403 {
		t.Fatalf("cross-origin PUT: %d", c)
	}
	if c := do(e.ts.URL); c != 200 {
		t.Fatalf("same-origin PUT: %d", c)
	}
	if c := do("https://ok.example"); c != 200 {
		t.Fatalf("allowed origin PUT: %d", c)
	}
	if c := do(""); c != 200 {
		t.Fatalf("no Origin (tools): %d", c)
	}
	// GETs are not state-changing.
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/tx", nil)
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("cross-origin GET: %d", resp.StatusCode)
	}
	// WebSocket upgrades are checked too (the socket can call every endpoint).
	ws := "ws" + strings.TrimPrefix(e.ts.URL, "http") + "/ws"
	if _, _, err := websocket.DefaultDialer.Dial(ws, http.Header{"Origin": {"http://evil.example"}}); err == nil {
		t.Fatal("cross-origin WebSocket accepted")
	}
	c, _, err := websocket.DefaultDialer.Dial(ws, http.Header{"Origin": {e.ts.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var hello struct {
		Type string                    `json:"type"`
		Data map[string]map[string]any `json:"data"`
	}
	if err := c.ReadJSON(&hello); err != nil {
		t.Fatal(err)
	}
	if hello.Data["audio"]["enabled"] != true || hello.Data["tx"]["available"] != true {
		t.Fatalf("hello audio/tx: %v %v", hello.Data["audio"], hello.Data["tx"])
	}
	// Live audio status follows.
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var m struct {
			Type string `json:"type"`
		}
		if err := c.ReadJSON(&m); err != nil {
			t.Fatal("no audio status on the socket:", err)
		}
		if m.Type == "audio" {
			break
		}
	}
}
