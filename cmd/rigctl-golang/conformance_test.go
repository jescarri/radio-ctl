package main

import (
	"bytes"
	"net"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// startDaemon runs the real rigctld server over FakeRig on a random port.
func startDaemon(t *testing.T, cfg rigctld.Config) (string, *transport.FakeRig) {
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
	srv := rigctld.New(r, cfg)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); r.Close() })
	return ln.Addr().String(), f
}

func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb, strings.NewReader(""))
	return out.String(), errb.String(), code
}

func TestGetsPrintPlainValues(t *testing.T) {
	ep, _ := startDaemon(t, rigctld.Config{})
	out, errs, code := runCLI(t, "-r", ep, "f", "m", "l", "AF", "\\get_ctcss_tone", "s")
	if code != 0 || errs != "" {
		t.Fatalf("code %d stderr %q", code, errs)
	}
	if out != "146940000\nFM\n15000\n0.188235\n885\n0\nNone\n" {
		t.Fatalf("stdout %q", out)
	}
}

func TestSetsAndDefaults(t *testing.T) {
	ep, f := startDaemon(t, rigctld.Config{})
	// "M USB" gets passband 0; the following "f" is not swallowed.
	out, errs, code := runCLI(t, "-r", ep, "F", "145500000", "M", "USB", "f", "m")
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, errs)
	}
	if out != "145500000\nUSB\n2300\n" {
		t.Fatalf("stdout %q", out)
	}
	if v := f.Current(); v.Freq != 145_500_000 {
		t.Fatalf("radio %+v", v)
	}
}

func TestErrorsAndExitCodes(t *testing.T) {
	ep, f := startDaemon(t, rigctld.Config{})
	_, errs, code := runCLI(t, "-r", ep, "T", "1")
	if code != 1 || !strings.Contains(errs, "set_ptt: error = Command rejected by the rig") {
		t.Fatalf("code %d stderr %q", code, errs)
	}
	f.Snapshot(func(f *transport.FakeRig) {
		if f.PTT {
			t.Fatal("radio keyed")
		}
	})
	if _, _, code := runCLI(t, "-r", ep, "nosuch"); code != 2 {
		t.Fatalf("unknown command exit %d", code)
	}
	if _, errs, code := runCLI(t, "-r", ep, "F"); code != 2 || !strings.Contains(errs, "needs 1 argument") {
		t.Fatalf("missing arg: %d %q", code, errs)
	}
}

func TestListingsAndLongOutput(t *testing.T) {
	ep, _ := startDaemon(t, rigctld.Config{})
	out, _, code := runCLI(t, "-r", ep, "M", "?", "\\get_vfo_list", "\\get_mode_bandwidths", "FM")
	if code != 0 {
		t.Fatal(code)
	}
	for _, want := range []string{" CW USB LSB FM", "VFOA VFOB SubA SubB MainA MainB Sub Main MEM ", "Wide=0Hz"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	out, _, _ = runCLI(t, "-r", ep, "\\chk_vfo", "\\dump_state")
	if !strings.HasPrefix(out, "0\n1\n3044\n") || !strings.Contains(out, "done") {
		t.Fatalf("dump_state via CLI: %q", out[:min(len(out), 80)])
	}
}

func TestVFOModeAndStdin(t *testing.T) {
	ep, _ := startDaemon(t, rigctld.Config{VFOMode: true})
	var out, errb bytes.Buffer
	code := Run([]string{"-r", ep, "-o", "-"}, &out, &errb, strings.NewReader("# comment\nf Main\nF Sub 145300000\nf Sub\n"))
	if code != 0 || out.String() != "146940000\n145300000\n" {
		t.Fatalf("code %d out %q err %q", code, out.String(), errb.String())
	}
}

func TestSplitCommands(t *testing.T) {
	got, err := splitCommands([]string{"F", "145000000", "M", "USB", "f", "L", "AF", "0.5", "g", "MEM", "\\get_level", "SQL"}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"F 145000000", "M USB 0", "f", "L AF 0.5", "g MEM 0", "\\get_level SQL"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestOptions(t *testing.T) {
	o, cmds, err := parseOptions([]string{"-m", "3044", "--rig-file=h:1", "--timeout", "250", "-o", "f"})
	if err != nil || o.endpoint != "h:1" || o.timeout != 250*time.Millisecond || !o.vfoMode || len(cmds) != 1 {
		t.Fatalf("%+v %v %v", o, cmds, err)
	}
	if out, _, code := runCLI(t, "--version"); code != 0 || !strings.Contains(out, "rigctl-golang") {
		t.Fatal("version")
	}
}
