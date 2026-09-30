package main

import (
	"net"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctlclient"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

func dialDaemon(t *testing.T) *rigctlclient.Client {
	t.Helper()
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Guard: transport.NoTransmitGuard, Timeout: 300 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link})
	if err != nil {
		t.Fatal(err)
	}
	srv := rigctld.New(r, rigctld.Config{})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go srv.Serve(ln)
	c, err := rigctlclient.Dial(ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); srv.Close(); r.Close() })
	return c
}

// Regression: the console used to wait for an RPRT line after every get, which
// upstream-compatible rigctld never sends for a successful get.
func TestExecuteGetDoesNotBlock(t *testing.T) {
	c := dialDaemon(t)
	done := make(chan []string, 1)
	go func() { done <- execute(c, "f") }()
	select {
	case got := <-done:
		if strings.Join(got, "|") != "146940000" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("get_freq blocked the console")
	}
}

func TestExecuteSetAndErrors(t *testing.T) {
	c := dialDaemon(t)
	if got := execute(c, "F 145500000"); strings.Join(got, "|") != "OK" {
		t.Fatalf("set: %q", got)
	}
	if got := execute(c, "m"); strings.Join(got, "|") != "FM|15000" {
		t.Fatalf("mode: %q", got)
	}
	if got := execute(c, "T 1"); len(got) != 1 || !strings.Contains(got[0], "rejected") {
		t.Fatalf("ptt: %q", got)
	}
	if got := execute(c, "bogus"); !strings.Contains(got[0], "unknown command") {
		t.Fatalf("unknown: %q", got)
	}
}
