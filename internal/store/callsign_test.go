package store

import "testing"

func TestCallsign(t *testing.T) {
	s, _, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Callsign() != "" {
		t.Fatal("callsign set on a fresh database")
	}
	for in, want := range map[string]string{"xe1abc": "XE1ABC", " W6ABC-9 ": "W6ABC-9", "ve7xyz/p": "VE7XYZ/P", "2E0ABC": "2E0ABC"} {
		got, err := s.PutCallsign(in)
		if err != nil || got != want || s.Callsign() != want {
			t.Errorf("%q: %q %v (stored %q)", in, got, err, s.Callsign())
		}
	}
	for _, bad := range []string{"hello world", "ABC", "W6ABC-16", "<script>"} {
		if _, err := s.PutCallsign(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := s.PutCallsign(""); err != nil || s.Callsign() != "" {
		t.Fatal("clearing failed")
	}
}
