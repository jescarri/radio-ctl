package rigctlclient

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

func dial(t *testing.T) *Client {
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
	c, err := Dial(ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); srv.Close(); r.Close() })
	return c
}

func TestFraming(t *testing.T) {
	c := dial(t)
	cases := []struct {
		line   string
		values []string
		code   int
	}{
		{"f", []string{"146940000"}, 0},
		{"\\get_freq", []string{"146940000"}, 0},
		{"m", []string{"FM", "15000"}, 0},
		{"l AF", []string{"0.188235"}, 0}, // ERP record without a key
		{"F 145500000", nil, 0},
		{"T 1", nil, -9},
		{"\\chk_vfo", []string{"0"}, 0}, // never ERP-terminated upstream
		{"s", []string{"0", "None"}, 0},
		// Upstream prints no newline before RPRT here; the client still frames it.
		{"\\get_mode_bandwidths FM", []string{"Mode=FM", "Normal=15000Hz", "Narrow=6000Hz", "Wide=0Hz"}, 0},
		{"\\get_vfo_list", []string{"VFOA VFOB SubA SubB MainA MainB Sub Main MEM "}, 0}, // control byte stripped
		{"n", nil, -9},
	}
	for _, tc := range cases {
		rep, err := c.Do(tc.line)
		if err != nil {
			t.Fatalf("%q: %v", tc.line, err)
		}
		if strings.Join(rep.Values, "|") != strings.Join(tc.values, "|") || rep.Code != tc.code {
			t.Errorf("%q: values %q code %d, want %q %d", tc.line, rep.Values, rep.Code, tc.values, tc.code)
		}
	}
	rep, _ := c.Do("\\get_modes")
	if len(rep.Values) < 6 || rep.Values[0] != "CW USB LSB FM" || !strings.HasPrefix(rep.Values[len(rep.Values)-1], "\tCWR") {
		t.Fatalf("get_modes %q", rep.Values)
	}
}

func TestErrors(t *testing.T) {
	c := dial(t)
	if _, err := c.Do("bogus"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown: %v", err)
	}
	rep, err := c.Do("L FOO 1")
	if err != nil || rep.Err() == nil || !strings.Contains(rep.Err().Error(), "Feature not available") {
		t.Fatalf("rep %+v err %v", rep, err)
	}
	// The connection is still in sync after errors.
	if rep, _ := c.Do("f"); len(rep.Values) != 1 || rep.Values[0] != "146940000" {
		t.Fatalf("desync: %q", rep.Values)
	}
}
