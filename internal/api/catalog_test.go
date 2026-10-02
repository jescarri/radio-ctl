package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// callAny is call() for endpoints that return arrays or non-JSON bodies.
func (e *env) raw(t *testing.T, method, path, body string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestSatelliteCatalogAPI(t *testing.T) {
	e := newEnv(t)
	code, body, _ := e.raw(t, "GET", "/api/v1/satellites", "")
	var sats []map[string]any
	json.Unmarshal([]byte(body), &sats)
	if code != 200 || len(sats) != 4 {
		t.Fatalf("seed list %d %s", code, body)
	}

	code, out := e.call(t, "POST", "/api/v1/satellites", `{"name":"PO-101","norad_id":43678,"transponders":[
		{"name":"FM","uplink_low_hz":437500000,"downlink_low_hz":145900000,"tone_hz":141.3,"uplink_band":"Main"}]}`)
	if code != 201 || out["status"] != "active" {
		t.Fatalf("create %d %v", code, out)
	}
	id := int(out["id"].(float64))
	tid := int(out["transponders"].([]any)[0].(map[string]any)["id"].(float64))

	if code, out := e.call(t, "POST", "/api/v1/satellites", `{"name":"po-101"}`); code != 400 || !strings.Contains(out["error"].(string), "already exists") {
		t.Fatalf("duplicate: %d %v", code, out)
	}
	if code, _ := e.call(t, "POST", "/api/v1/satellites", `{"name":"x","transponders":[{"name":"t","uplink_low_hz":145900000,"downlink_low_hz":145800000}]}`); code != 400 {
		t.Fatal("same-band transponder accepted")
	}

	// Apply: satellite mode on, uplink on MAIN (as configured), downlink on SUB.
	out = e.ok(t, "POST", fmt.Sprintf("/api/v1/satellites/%d/transponders/%d/apply", id, tid), "")
	if out["applied"] != "PO-101" {
		t.Fatalf("apply %v", out)
	}
	e.fake.Snapshot(func(f *transport.FakeRig) {
		main, sub := f.Bands[0].VFO[f.Bands[0].Cur], f.Bands[1].VFO[f.Bands[1].Cur]
		if !f.SatMode || main.Freq != 437_500_000 || sub.Freq != 145_900_000 || f.Bands[0].RptrTone != 1413 {
			t.Fatalf("radio sat=%v main=%d sub=%d tone=%d", f.SatMode, main.Freq, sub.Freq, f.Bands[0].RptrTone)
		}
	})

	// Linear passband tuning: AO-7 is inverting.
	var ao7 map[string]any
	for _, s := range sats {
		if s["name"] == "AO-7" {
			ao7 = s
		}
	}
	aid := int(ao7["id"].(float64))
	atid := int(ao7["transponders"].([]any)[0].(map[string]any)["id"].(float64))
	out = e.ok(t, "POST", fmt.Sprintf("/api/v1/satellites/%d/transponders/%d/apply", aid, atid), `{"downlink_hz":145935000}`)
	st := out["state"].(map[string]any)["vfos"].(map[string]any)
	if st["Sub"].(map[string]any)["freq_hz"].(float64) != 432_165_000 || st["Main"].(map[string]any)["mode"] != "USB" {
		t.Fatalf("AO-7 state %v", st)
	}

	// Transponder add/update/delete, then satellite delete.
	if code, out = e.call(t, "POST", fmt.Sprintf("/api/v1/satellites/%d/transponders", id), `{"name":"Beacon","uplink_low_hz":437500000,"downlink_low_hz":145910000}`); code != 201 {
		t.Fatalf("add transponder %d %v", code, out)
	}
	if code, _ := e.call(t, "POST", fmt.Sprintf("/api/v1/satellites/%d/transponders", id), `{"name":"Beacon","uplink_low_hz":437500000,"downlink_low_hz":145910000}`); code != 400 {
		t.Fatal("duplicate transponder name accepted")
	}
	tp2 := int(out["transponders"].([]any)[1].(map[string]any)["id"].(float64))
	e.ok(t, "PUT", fmt.Sprintf("/api/v1/satellites/%d/transponders/%d", id, tp2), `{"name":"Beacon","uplink_low_hz":437500000,"downlink_low_hz":145920000}`)
	e.ok(t, "DELETE", fmt.Sprintf("/api/v1/satellites/%d/transponders/%d", id, tp2), "")
	if code, _ := e.call(t, "DELETE", fmt.Sprintf("/api/v1/satellites/%d/transponders/%d", id, tp2), ""); code != 404 {
		t.Fatal("deleted transponder still found")
	}
	e.ok(t, "PUT", fmt.Sprintf("/api/v1/satellites/%d", id), `{"name":"PO-101","status":"inactive","transponders":[]}`)
	e.ok(t, "DELETE", fmt.Sprintf("/api/v1/satellites/%d", id), "")
	if code, _ := e.call(t, "GET", fmt.Sprintf("/api/v1/satellites/%d", id), ""); code != 404 {
		t.Fatal("deleted satellite still found")
	}
	if code, _ := e.call(t, "GET", "/api/v1/satellites/abc", ""); code != 400 {
		t.Fatal("bad id accepted")
	}
}

func TestRepeaterAndSimplexAPI(t *testing.T) {
	e := newEnv(t)
	if out := e.ok(t, "GET", "/api/v1/repeaters/suggest?output_hz=444100000", ""); out["shift"] != "+" || out["offset_hz"].(float64) != 5_000_000 {
		t.Fatalf("suggest %v", out)
	}
	if code, _ := e.call(t, "GET", "/api/v1/repeaters/suggest?output_hz=7000000", ""); code != 400 {
		t.Fatal("out-of-band suggest accepted")
	}
	// Quick entry: only output and tone; shift/offset from the band plan.
	code, out := e.call(t, "POST", "/api/v1/repeaters", `{"name":"W6ABC","output_hz":147120000,"tone_hz":100,"callsign":"W6ABC"}`)
	if code != 201 || out["shift"] != "+" || out["tone_mode"] != "tone" {
		t.Fatalf("create %d %v", code, out)
	}
	id := int(out["id"].(float64))
	e.ok(t, "POST", fmt.Sprintf("/api/v1/repeaters/%d/apply", id), `{"memory_channel":9}`)
	e.fake.Snapshot(func(f *transport.FakeRig) {
		b := f.Bands[0]
		if b.VFO[b.Cur].Freq != 147_120_000 || b.Duplex != civ.S_SPL_DUP_POS || b.RptrTone != 1000 || f.Mem[9].Freq != 147_120_000 {
			t.Fatalf("radio %+v mem9=%+v", b, f.Mem[9])
		}
	})
	code, body, _ := e.raw(t, "GET", "/api/v1/repeaters", "")
	if code != 200 || !strings.Contains(body, "local-146.940") || !strings.Contains(body, "W6ABC") {
		t.Fatalf("list %s", body)
	}
	e.ok(t, "PUT", fmt.Sprintf("/api/v1/repeaters/%d", id), `{"name":"W6ABC","output_hz":147120000,"shift":"+","offset_hz":600000,"tone_mode":"tsql","tone_hz":100}`)
	e.ok(t, "DELETE", fmt.Sprintf("/api/v1/repeaters/%d", id), "")

	code, out = e.call(t, "POST", "/api/v1/simplex", `{"name":"uhf-2","freq_hz":446500000}`)
	if code != 201 {
		t.Fatalf("simplex %d %v", code, out)
	}
	sid := int(out["id"].(float64))
	e.ok(t, "POST", fmt.Sprintf("/api/v1/simplex/%d/apply", sid), "")
	if f := e.fake.Current(); f.Freq != 446_500_000 {
		t.Fatalf("radio %+v", f)
	}
	e.ok(t, "DELETE", fmt.Sprintf("/api/v1/simplex/%d", sid), "")

	// Presets remain a view of the same data.
	code, body, _ = e.raw(t, "GET", "/api/v1/presets", "")
	if code != 200 || !strings.Contains(body, `"name":"RS-44"`) || strings.Contains(body, "W6ABC") {
		t.Fatalf("presets %s", body)
	}
}

func TestSettingsExportImportAPI(t *testing.T) {
	e := newEnv(t)
	if out := e.ok(t, "PUT", "/api/v1/settings", `{"theme":"dark","step_hz":12500}`); out["theme"] != "dark" {
		t.Fatalf("settings %v", out)
	}
	code, y, h := e.raw(t, "GET", "/api/v1/export", "")
	if code != 200 || h.Get("Content-Type") != "application/yaml" || !strings.Contains(y, "name: SO-50") || !strings.Contains(y, "theme: dark") {
		t.Fatalf("export %d %s\n%s", code, h.Get("Content-Type"), y)
	}
	if code, j, _ := e.raw(t, "GET", "/api/v1/export?format=json", ""); code != 200 || !strings.Contains(j, `"satellites"`) {
		t.Fatalf("json export %d", code)
	}
	// Replace with a document holding one satellite only.
	doc := "satellites:\n  - name: CAS-4B\n    transponders:\n      - name: Linear\n        type: linear_inverting\n" +
		"        uplink_low_hz: 435210000\n        uplink_high_hz: 435230000\n        uplink_mode: LSB\n" +
		"        downlink_low_hz: 145915000\n        downlink_high_hz: 145935000\n        downlink_mode: USB\n"
	out := e.ok(t, "POST", "/api/v1/import?mode=replace", doc)
	if out["satellites"].(map[string]any)["created"].(float64) != 1 {
		t.Fatalf("import %v", out)
	}
	_, body, _ := e.raw(t, "GET", "/api/v1/satellites", "")
	if strings.Contains(body, "SO-50") || !strings.Contains(body, "CAS-4B") {
		t.Fatalf("after replace: %s", body)
	}
	// Merging the earlier export brings everything back.
	e.ok(t, "POST", "/api/v1/import", y)
	_, body, _ = e.raw(t, "GET", "/api/v1/satellites", "")
	if !strings.Contains(body, "SO-50") || !strings.Contains(body, "CAS-4B") {
		t.Fatalf("after merge: %s", body)
	}
	if code, out := e.call(t, "POST", "/api/v1/import", "satellites:\n  - name: bad\n    transponders:\n      - name: t\n        uplink_low_hz: 1\n        downlink_low_hz: 2\n"); code != 400 || !strings.Contains(out["error"].(string), `satellites[0] "bad"`) {
		t.Fatalf("bad import %d %v", code, out)
	}
	if code, _ := e.call(t, "POST", "/api/v1/import?mode=wipe", y); code != 400 {
		t.Fatal("bad mode accepted")
	}
}

func TestCatalogEventsOverWebSocket(t *testing.T) {
	e := newEnv(t)
	c := dialWS(t, e)
	readUntil(t, c, func(m map[string]any) bool { return m["type"] == "hello" })
	if code, out := e.call(t, "POST", "/api/v1/simplex", `{"name":"ev","freq_hz":145500000}`); code != 201 {
		t.Fatalf("create %d %v", code, out)
	}
	ev := readUntil(t, c, func(m map[string]any) bool {
		d, _ := m["data"].(map[string]any)
		return m["type"] == "event" && d["kind"] == "catalog"
	})
	d := ev["data"].(map[string]any)
	if d["name"] != "simplex" || d["text"] != "created" {
		t.Fatalf("event %v", d)
	}
}

func TestTransponderTune(t *testing.T) {
	e := newEnv(t)
	code, body, _ := e.raw(t, "GET", "/api/v1/satellites", "")
	var sats []struct {
		ID           int
		Name         string
		Transponders []struct{ ID int }
	}
	json.Unmarshal([]byte(body), &sats)
	if code != 200 {
		t.Fatal(body)
	}
	for _, s := range sats {
		if s.Name != "RS-44" {
			continue
		}
		base := fmt.Sprintf("/api/v1/satellites/%d/transponders/%d", s.ID, s.Transponders[0].ID)
		e.ok(t, "POST", base+"/apply", "")
		out := e.ok(t, "POST", base+"/tune", `{"downlink_hz":435620000}`)
		// Inverting: 10 kHz up the downlink passband = 10 kHz down from the uplink top.
		if out["uplink_hz"].(float64) != 145_985_000 || out["downlink_hz"].(float64) != 435_620_000 {
			t.Fatalf("tune %v", out)
		}
		st := e.ok(t, "GET", "/api/v1/state", "")["bands"].(map[string]any)
		if st["Sub"].(map[string]any)["freq_hz"].(float64) != 145_985_000 || st["Main"].(map[string]any)["mode"] != "USB" {
			t.Fatalf("bands %v", st)
		}
		return
	}
	t.Fatal("RS-44 not seeded")
}
