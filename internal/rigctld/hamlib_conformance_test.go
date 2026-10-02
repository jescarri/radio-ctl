package rigctld

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// upstream runs Hamlib's own rigctld (IC-910 backend) against a FakeRig over a
// pty. It is the conformance oracle for commands that change the radio, which
// cannot be captured from the live rig.
type upstream struct {
	fake *transport.FakeRig
	addr string
}

func startUpstream(t *testing.T) *upstream {
	t.Helper()
	bin, err := exec.LookPath("rigctld")
	if err != nil || os.Getenv("RADIO_CTL_SKIP_HAMLIB") != "" {
		t.Skip("Hamlib rigctld not installed; skipping the upstream conformance oracle")
	}
	p, err := transport.OpenPTY()
	if err != nil {
		t.Skip("no pty:", err)
	}
	f := transport.NewFakeRig()
	go f.Serve(p.Master)

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cmd := exec.Command(bin, "-m", "3044", "-r", p.SlavePath, "-s", "19200", "-T", "127.0.0.1", "-t", fmt.Sprint(port))
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		p.Close()
	})
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	u := &upstream{fake: f, addr: addr}
	// Disable Hamlib's cache so every get reaches the radio, like radio-ctl.
	u.exchange(t, "\\set_cache 0\n")
	return u
}

func (u *upstream) exchange(t *testing.T, input string) string {
	t.Helper()
	c, err := net.Dial("tcp", u.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, input)
	c.(*net.TCPConn).CloseWrite()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	b, _ := io.ReadAll(c)
	return string(b)
}

func takeFrames(f *transport.FakeRig) []string {
	var out []string
	f.Snapshot(func(f *transport.FakeRig) {
		for _, fr := range f.Received {
			out = append(out, fmt.Sprintf("% x", fr))
		}
		f.Received = nil
	})
	return out
}

// TestUpstreamConformance sends the same command to upstream rigctld and to
// radio-ctl, each driving an identical emulated IC-910, and requires the same
// response bytes and the same CI-V frames on the wire.
func TestUpstreamConformance(t *testing.T) {
	u := startUpstream(t)
	h := newHarness(t, Config{})
	takeFrames(u.fake)

	cmds := []string{
		"F 145500000", "f", "F 145600000.000000", "M USB 0", "m", "M CW 600", "m", "M FM 0", "m",
		"M FM -1", "V Sub", "F 435100000", "f", "V Main", "f",
		"L AF 0.5", "l AF", "L SQL 0.25", "l SQL", "L RFPOWER 0.1", "l RFPOWER",
		"l KEYSPD", "L CWPITCH 700", "l CWPITCH", "L ATT 20", "l ATT", "L ATT 0",
		"L PREAMP 20", "l PREAMP", "L PREAMP 0", "L VOXDELAY 7", "l VOXDELAY", "L VOXGAIN 0.3", "l VOXGAIN",
		"L IF 100", "l IF", "l RAWSTR",
		"U NB 1", "u NB", "U NB 0", "U TONE 1", "u TONE", "U TSQL 1", "u TSQL", "U FBKIN 1", "u FBKIN", "U FBKIN 0",
		"U AFC 1", "u AFC", "U SCOPE 1", "u SCOPE", "U SCOPE 0",
		"C 1000", "c", "\\set_ctcss_sql 1318", "\\get_ctcss_sql", "C 999",
		"R -", "R +", "R 0", "O 600000", "o", "O 5000000", "o",
		"N 12500", "N 7", "E 5", "E 106", "G CPY", "G FROM_VFO", "G MCL", "g STOP 0",
		"\\get_dcd", "t", "T 1", "\\get_powerstat",
		"S 1 Sub", "\\get_func SATMODE", "s", "S 0 Sub", "U SATMODE 0", "s",
	}
	var mismatch int
	for _, cmd := range cmds {
		want := u.exchange(t, cmd+"\n")
		wantFr := takeFrames(u.fake)
		got := h.exchange(t, cmd+"\n")
		gotFr := takeFrames(h.fake)
		if dev, ok := knownDeviations[cmd]; ok {
			t.Logf("%-20q documented deviation: %s", cmd, dev)
			continue
		}
		if got != want {
			mismatch++
			t.Errorf("%-24q response: upstream %q, radio-ctl %q", cmd, want, got)
		}
		// What reaches the radio as a change must be identical; extra reads
		// (rig.c verifies a set with get_freq) are logged only.
		if w, g := writes(wantFr), writes(gotFr); strings.Join(g, "|") != strings.Join(w, "|") {
			mismatch++
			t.Errorf("%-24q CI-V writes:\n  upstream  %q\n  radio-ctl %q", cmd, w, g)
		} else if strings.Join(gotFr, "|") != strings.Join(wantFr, "|") {
			t.Logf("%-20q reads differ: upstream %d frames, radio-ctl %d", cmd, len(wantFr), len(gotFr))
		}
	}
	t.Logf("%d commands compared, %d mismatches", len(cmds), mismatch)
}

// knownDeviations are commands where radio-ctl intentionally differs from
// Hamlib 4.6.2 (docs/COMMANDS.md, "rigctld parity").
var knownDeviations = map[string]string{
	"M USB 0":            "upstream follows set_mode with 1A 03 <width>, which is the IC-910's VOX-delay parameter; radio-ctl never touches VOX delay",
	"M CW 600":           "upstream sends no filter byte (and clobbers VOX delay via 1A 03); radio-ctl selects the narrow filter with 06 03 02",
	"M FM 0":             "upstream clobbers VOX delay via 1A 03",
	"m":                  "follows from the set_mode deviation (upstream leaves the filter normal)",
	"L VOXDELAY 7":       "upstream's earlier set_mode calls overwrote VOX delay, so the two emulated radios hold different state",
	"l VOXDELAY":         "see L VOXDELAY 7",
	"T 1":                "transmit is disabled by default in radio-ctl (RPRT -9, nothing sent)",
	"S 1 Sub":            "radio-ctl follows Hamlib master (split with a Main/Sub TX VFO enables SATMODE); Hamlib 4.6.2 ignores it",
	"\\get_func SATMODE": "follows from S 1 Sub",
	"s":                  "follows from S 1 Sub (4.6.2 never records the split)",
	"S 0 Sub":            "follows from S 1 Sub",
}

func writes(frames []string) []string {
	var out []string
	for _, f := range frames {
		var b []byte
		for _, x := range strings.Fields(f) {
			var v byte
			fmt.Sscanf(x, "%02x", &v)
			b = append(b, v)
		}
		if !civ.IsReadOnlyFrame(b) {
			out = append(out, f)
		}
	}
	return out
}

// TestNetrigctlClient drives radio-ctl with Hamlib's own network client
// (rigctl -m 2 = NET rigctl), which performs the \chk_vfo + \dump_state
// handshake and parses every reply — the path WSJT-X, fldigi and friends use.
func TestNetrigctlClient(t *testing.T) {
	bin, err := exec.LookPath("rigctl")
	if err != nil || os.Getenv("RADIO_CTL_SKIP_HAMLIB") != "" {
		t.Skip("Hamlib rigctl not installed")
	}
	h := newHarness(t, Config{})
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"-m", "2", "-r", h.addr}, args...)...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("rigctl %v: %v\n%s", args, err, out)
		}
		// netrigctl announces the daemon version it read from \dump_state,
		// exactly as it does against upstream rigctld.
		first, rest, _ := strings.Cut(string(out), "\n")
		if first != "rigctld: "+HamlibVersion {
			t.Fatalf("netrigctl did not parse rigctld_version: %q", first)
		}
		return rest
	}
	if got := run("f", "m", "t", "o", "c", "l", "AF", "u", "TSQL"); got != "146940000\nFM\n15000\n0\n600000\n885\n0.188235\n0\n" {
		t.Fatalf("gets via netrigctl:\n%q", got)
	}
	run("F", "145525000", "M", "USB", "0", "L", "AF", "0.25", "U", "NB", "1", "C", "1000")
	if got := run("f", "m", "l", "AF", "u", "NB", "c"); got != "145525000\nUSB\n2300\n0.247059\n1\n1000\n" {
		t.Fatalf("after sets via netrigctl:\n%q", got)
	}
	if f := h.fake.Current(); f.Freq != 145_525_000 || f.Mode != byte(civ.ModeUSB) {
		t.Fatalf("radio %+v", f)
	}
	// The PTT request travels through netrigctl and is refused by radio-ctl.
	cmd := exec.Command(bin, "-m", "2", "-r", h.addr, "T", "1")
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "rejected") {
		t.Fatalf("expected PTT rejection, got %q", out)
	}
	h.fake.Snapshot(func(f *transport.FakeRig) {
		if f.PTT {
			t.Fatal("radio keyed")
		}
	})
}
