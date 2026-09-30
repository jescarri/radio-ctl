package main

import (
	"bufio"
	"io"
	"net"
	"testing"
)

// fakeServer pipes a canned rigctld response back at the reader, optionally
// closing early to simulate a dead connection.
func pipeReader(t *testing.T, response string, closeAfter bool) *bufio.Reader {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close() })
	go func() {
		defer server.Close()
		if response != "" {
			io.WriteString(server, response)
		}
		if closeAfter {
			server.Close()
		}
	}()
	return bufio.NewReader(client)
}

func TestReadResponseModernRPRT(t *testing.T) {
	r := pipeReader(t, "MAIN\nRPRT 0\n", false)
	lines, err := readResponse(r)
	if err != nil {
		t.Fatalf("readResponse: %v", err)
	}
	want := []string{"MAIN", "RPRT 0"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestReadResponseMultiValueLines(t *testing.T) {
	r := pipeReader(t, "FM\n1\nRPRT 0\n", false)
	lines, err := readResponse(r)
	if err != nil {
		t.Fatalf("readResponse: %v", err)
	}
	want := []string{"FM", "1", "RPRT 0"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestReadResponseLegacyOK(t *testing.T) {
	r := pipeReader(t, "435000000\nOK\n", false)
	lines, err := readResponse(r)
	if err != nil {
		t.Fatalf("readResponse: %v", err)
	}
	want := []string{"435000000", "OK"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestReadResponseRPRTError(t *testing.T) {
	r := pipeReader(t, "RPRT -2\n", false)
	lines, err := readResponse(r)
	if err != nil {
		t.Fatalf("readResponse: %v", err)
	}
	want := []string{"RPRT -2"}
	if len(lines) != 1 || lines[0] != want[0] {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
}

func TestReadResponseEOFWithoutTerminator(t *testing.T) {
	r := pipeReader(t, "MAIN\n", true)
	lines, err := readResponse(r)
	if err == nil {
		t.Fatal("expected an error when the connection dies without a terminator")
	}
	if len(lines) != 1 || lines[0] != "MAIN" {
		t.Fatalf("lines = %q, want [MAIN]", lines)
	}
}

func TestIsTerminator(t *testing.T) {
	cases := map[string]bool{
		"RPRT 0":    true,
		"RPRT -2":   true,
		"OK":        true,
		"ERR":       true,
		"MAIN":      false,
		"435000000": false,
		"":          false,
		"RPRT":      false, // bare token is not a terminator line
	}
	for line, want := range cases {
		if got := isTerminator(line); got != want {
			t.Errorf("isTerminator(%q) = %v, want %v", line, got, want)
		}
	}
}
