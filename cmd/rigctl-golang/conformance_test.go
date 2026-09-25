package main

import (
	"bytes"
	"net"
	"strings"
	"testing"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// startRigctld spins up the real rigctld server over a FakeRig-backed Rig on a
// random port and returns its host:port.
func startRigctld(t *testing.T) string {
	t.Helper()
	fr := transport.NewFakeRig()
	r, err := rig.New(rig.Config{Transport: fr})
	if err != nil {
		t.Fatalf("rig.New: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	srv := rigctld.New(r, r, rigctld.Config{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// runCLI runs the CLI core against endpoint and returns stdout.
func runCLI(t *testing.T, endpoint string, args ...string) (string, int) {
	t.Helper()
	full := append([]string{"-r", endpoint}, args...)
	var out bytes.Buffer
	code := Run(full, &out)
	return out.String(), code
}

// TestConformanceGetCommands drives read commands through the CLI and checks the
// response shapes (value line + RPRT 0 terminator).
func TestConformanceGetCommands(t *testing.T) {
	ep := startRigctld(t)

	out, code := runCLI(t, ep, "f")
	if code != 0 {
		t.Fatalf("get_freq exit=%d out=%q", code, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || lines[1] != "RPRT 0" {
		t.Fatalf("get_freq = %q, want <hz> + RPRT 0", out)
	}

	out, code = runCLI(t, ep, "m")
	if code != 0 {
		t.Fatalf("get_mode exit=%d out=%q", code, out)
	}
	lines = strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || lines[1] != "RPRT 0" {
		t.Fatalf("get_mode = %q", out)
	}
}

// TestConformanceSetGetRoundTrip sets freq+mode via the CLI and reads them back.
func TestConformanceSetGetRoundTrip(t *testing.T) {
	ep := startRigctld(t)

	if out, code := runCLI(t, ep, "F", "146000000"); code != 0 || !strings.Contains(out, "RPRT 0") {
		t.Fatalf("set_freq = %q (exit %d)", out, code)
	}
	if out, code := runCLI(t, ep, "M", "USB"); code != 0 || !strings.Contains(out, "RPRT 0") {
		t.Fatalf("set_mode = %q (exit %d)", out, code)
	}

	out, _ := runCLI(t, ep, "f")
	if !strings.Contains(out, "146000000") {
		t.Fatalf("freq round-trip missing 146000000: %q", out)
	}
	out, _ = runCLI(t, ep, "m")
	if !strings.Contains(out, "USB") {
		t.Fatalf("mode round-trip missing USB: %q", out)
	}
}

// TestConformanceMultiCommand verifies the CLI splits a multi-command line using
// the arity table ("F <hz> M <mode>" -> two commands).
func TestConformanceMultiCommand(t *testing.T) {
	ep := startRigctld(t)

	out, code := runCLI(t, ep, "F", "435000000", "M", "FM")
	if code != 0 {
		t.Fatalf("multi exit=%d out=%q", code, out)
	}
	// Two commands -> two RPRT 0 terminators.
	if n := strings.Count(out, "RPRT 0"); n != 2 {
		t.Fatalf("expected 2 RPRT 0 lines, got %d: %q", n, out)
	}
}

// TestConformanceError reports a non-zero exit when the server rejects (e.g. an
// unsupported op returns ENIMPL).
func TestConformanceError(t *testing.T) {
	ep := startRigctld(t)

	// set_bank is unsupported on IC-910 -> RPRT -4, and the CLI should exit non-zero.
	out, code := runCLI(t, ep, "B", "1")
	if !strings.Contains(out, "RPRT -4") {
		t.Fatalf("set_bank = %q, want RPRT -4", out)
	}
	if code == 0 {
		t.Fatalf("expected non-zero exit on error response")
	}
}

// TestCLIHelpAndVersion checks the no-network paths.
func TestCLIHelpAndVersion(t *testing.T) {
	var out bytes.Buffer
	if code := Run([]string{"--help"}, &out); code != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("--help = %d %q", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"--version"}, &out); code != 0 || !strings.Contains(out.String(), "rigctl-golang") {
		t.Fatalf("--version = %d %q", code, out.String())
	}
}

// TestClientTerminatorDetection pins the client's response-terminator logic.
func TestClientTerminatorDetection(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"RPRT 0", true},
		{"RPRT -4", true},
		{"OK", true},
		{"ERR", true},
		{"145000000", false}, // value line, not a terminator
		{"USB", false},
	}
	for _, c := range cases {
		if got := isTerminator(c.line); got != c.want {
			t.Errorf("isTerminator(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}
