package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func waitPort(t *testing.T, addr string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s never came up", addr)
}

// startDaemon runs the real daemon entry point against the built-in emulator.
func startDaemon(t *testing.T, extra ...string) (rigAddr, apiAddr string, done <-chan int) {
	t.Helper()
	rigAddr, apiAddr = freePort(t), freePort(t)
	dir := t.TempDir()
	args := append([]string{"--fake-rig", "--sat-sync=false", "--rigctld-addr", rigAddr, "--api-addr", apiAddr,
		"--db", filepath.Join(dir, "radio-ctl.db"), "--presets", filepath.Join(dir, "presets.json"), "--meter-poll", "100ms", "--log-level", "error"}, extra...)
	ch := make(chan int, 1)
	go func() { ch <- run(args) }()
	waitPort(t, rigAddr)
	waitPort(t, apiAddr)
	return rigAddr, apiAddr, ch
}

func rigctl(t *testing.T, addr, input string) string {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, input)
	c.(*net.TCPConn).CloseWrite()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, _ := io.ReadAll(c)
	return string(b)
}

func TestDaemonEndToEnd(t *testing.T) {
	rigAddr, apiAddr, done := startDaemon(t)

	if got := rigctl(t, rigAddr, "F 145500000\nf\nT 1\n"); got != "RPRT 0\n145500000\nRPRT -9\n" {
		t.Fatalf("rigctld: %q", got)
	}

	// The API sees the change made over rigctld (one shared state engine).
	resp, err := http.Get("http://" + apiAddr + "/api/v1/freq")
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	json.NewDecoder(resp.Body).Decode(&f)
	resp.Body.Close()
	if f["hz"].(float64) != 145500000 {
		t.Fatalf("api freq %v", f)
	}

	// The browser console is served at /.
	resp, err = http.Get("http://" + apiAddr + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	page := string(body)
	if !strings.Contains(page, `<div id="app">`) || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("console shell not served: %d bytes, cache %q", len(body), resp.Header.Get("Cache-Control"))
	}
	// The hashed bundle the page references is served, cacheable forever.
	i := strings.Index(page, `src="/assets/`)
	if i < 0 {
		t.Fatalf("no script in %s", page)
	}
	src := page[i+5:]
	src = src[:strings.Index(src, `"`)]
	resp, err = http.Get("http://" + apiAddr + src)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("%s: %d %q", src, resp.StatusCode, resp.Header.Get("Cache-Control"))
	}

	// The WebSocket streams a change made through rigctld, and meter polling.
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+apiAddr+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, b, err := ws.ReadMessage(); err != nil || !strings.Contains(string(b), `"type":"hello"`) {
		t.Fatalf("first frame must be hello: %s %v", b, err)
	}
	go func() { // no t.Fatal off the test goroutine
		if c, err := net.Dial("tcp", rigAddr); err == nil {
			io.WriteString(c, "F 146520000\n")
			bufio.NewReader(c).ReadString('\n')
			c.Close()
		}
	}()
	sawFreq, sawMeter := false, false
	for !(sawFreq && sawMeter) {
		_, b, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("ws: %v (freq=%v meter=%v)", err, sawFreq, sawMeter)
		}
		var m struct {
			Type string
			Data map[string]any
		}
		json.Unmarshal(b, &m)
		if m.Type == "event" && m.Data["kind"] == "freq" && m.Data["hz"].(float64) == 146520000 {
			sawFreq = true
		}
		if m.Type == "event" && m.Data["kind"] == "meter" {
			sawMeter = true
		}
	}

	// \halt stops the daemon cleanly.
	rigctl(t, rigAddr, "\\halt\n")
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("daemon did not stop on \\halt")
	}
}

func TestDaemonReadOnly(t *testing.T) {
	rigAddr, _, done := startDaemon(t, "--read-only")
	if got := rigctl(t, rigAddr, "f\nF 145000000\nL AF 0.5\nl AF\n"); got != "146940000\nRPRT -9\nRPRT -9\n0.188235\n" {
		t.Fatalf("read-only daemon: %q", got)
	}
	rigctl(t, rigAddr, "\\halt\n")
	<-done
}

func TestDaemonVFOModeAndPassword(t *testing.T) {
	rigAddr, _, done := startDaemon(t, "--vfo", "--password", "hunter2")
	// md5("hunter2")
	got := rigctl(t, rigAddr, "\\chk_vfo\nf Main\n\\password 2ab96390c7dbe3439de74d0c9b0b1767\nf Main\n")
	if got != "1\nRPRT -19\nRPRT 0\n146940000\n" {
		t.Fatalf("got %q", got)
	}
	c, _ := net.Dial("tcp", rigAddr)
	fmt.Fprintf(c, "\\password 2ab96390c7dbe3439de74d0c9b0b1767\n\\halt\n")
	bufio.NewReader(c).ReadString('\n')
	c.Close()
	<-done
}

func TestFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{}, // no device
		{"--fake-rig", "--read-only", "--allow-transmit"},
		{"--fake-rig", "--civ-addr", "zz"},
		{"--fake-rig", "--log-level", "loud"},
		{"--fake-rig", "--squelch", "loud"},
		{"--fake-rig", "--audio-capture", "fake", "--squelch", "hardware"}, // needs the FTDI serial port
		{"--fake-rig", "--ptt", "vox"},
		{"--fake-rig", "--allow-transmit", "--ptt", "rts-dtr"}, // needs the FTDI serial port
		{"--device", "/dev/null", "--ptt", "rts-dtr"},          // needs --allow-transmit
	} {
		if code := run(args); code != 2 {
			t.Errorf("run(%q) = %d, want 2", args, code)
		}
	}
	if code := run([]string{"--version"}); code != 0 {
		t.Fatal("--version")
	}
}

func TestDatabasePersistsAcrossRestarts(t *testing.T) {
	db := filepath.Join(t.TempDir(), "data.db")
	rigAddr, apiAddr, done := startDaemon(t, "--db", db)
	resp, err := http.Post("http://"+apiAddr+"/api/v1/repeaters", "application/json",
		strings.NewReader(`{"name":"persist-me","output_hz":147120000,"tone_hz":100}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create: %v %v", err, resp)
	}
	resp.Body.Close()
	rigctl(t, rigAddr, "\\halt\n")
	<-done

	rigAddr, apiAddr, done = startDaemon(t, "--db", db)
	defer func() { rigctl(t, rigAddr, "\\halt\n"); <-done }()
	resp, err = http.Get("http://" + apiAddr + "/api/v1/repeaters")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "persist-me") || !strings.Contains(string(b), "local-146.940") {
		t.Fatalf("after restart: %s", b)
	}
}

func TestLegacyPresetsMigrated(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "presets.json")
	os.WriteFile(legacy, []byte(`[{"name":"old-rpt","kind":"repeater","repeater":{"output_hz":146760000,"shift":"-","offset_hz":600000,"tone_mode":"none"}}]`), 0o644)
	rigAddr, apiAddr, done := startDaemon(t, "--db", filepath.Join(dir, "new.db"), "--presets", legacy)
	defer func() { rigctl(t, rigAddr, "\\halt\n"); <-done }()
	resp, err := http.Get("http://" + apiAddr + "/api/v1/repeaters")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	// Migrated entries replace the seed catalog on first start.
	if !strings.Contains(string(b), "old-rpt") || strings.Contains(string(b), "local-146.940") {
		t.Fatalf("repeaters: %s", b)
	}
}

func TestStrayArgumentRejected(t *testing.T) {
	if code := run([]string{"--fake-rig", "audio-playback", "hw:CARD=CODEC"}); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}
