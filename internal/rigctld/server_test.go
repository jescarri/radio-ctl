package rigctld

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

type harness struct {
	srv  *Server
	rig  *rig.Rig
	fake *transport.FakeRig
	addr string
}

func newHarness(t *testing.T, cfg Config) *harness {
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
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := New(r, cfg)
	go s.Serve(ln)
	t.Cleanup(func() { s.Close(); r.Close() })
	f.Snapshot(func(f *transport.FakeRig) { f.Received = nil })
	return &harness{srv: s, rig: r, fake: f, addr: ln.Addr().String()}
}

// exchange sends input on a fresh connection, half-closes it (like nc -q) and
// returns everything the server wrote before closing.
func (h *harness) exchange(t *testing.T, input string) string {
	t.Helper()
	c, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, input); err != nil {
		t.Fatal(err)
	}
	c.(*net.TCPConn).CloseWrite()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (h *harness) frames() []string {
	var out []string
	h.fake.Snapshot(func(f *transport.FakeRig) {
		for _, fr := range f.Received {
			out = append(out, fmt.Sprintf("% x", fr))
		}
		f.Received = nil
	})
	return out
}

// Entries whose oracle output was affected by civ-guard blocking a VFO
// selection Hamlib makes internally, or by live values that moved.
var oracleSkip = map[string]string{
	`\get_vfo_info Main`:  "guard blocked Hamlib's VFO swap",
	`+\get_vfo_info Main`: "guard blocked Hamlib's VFO swap",
	`\get_rig_info`:       "guard blocked Hamlib's VFO swap",
	"i":                   "guard blocked Hamlib's VFO swap",
	"x":                   "guard blocked Hamlib's VFO swap",
}

// TestOracleLiveTranscript replays every get-command captured from upstream
// rigctld talking to the real IC-910 and requires byte-identical output from
// radio-ctl talking to FakeRig preloaded with the same radio state.
func TestOracleLiveTranscript(t *testing.T) {
	raw, err := os.ReadFile("testdata/oracle_live_gets.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Entries []struct{ Cmd, Resp string }
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, Config{})
	for _, e := range fx.Entries {
		if why, skip := oracleSkip[e.Cmd]; skip {
			t.Logf("skip %q: %s", e.Cmd, why)
			continue
		}
		want := strings.ReplaceAll(e.Resp, "Hamlib 4.6.2 2025-02-09T21:03:50Z SHA=870364 64-bit", HamlibVersion)
		if e.Cmd == "l STRENGTH" {
			want = "-52\n" // live signal moved between captures; FakeRig holds raw 16
		}
		got := h.exchange(t, e.Cmd+"\n")
		if got != want {
			t.Errorf("%q:\n got  %q\n want %q", e.Cmd, got, want)
		}
	}
}

func TestDumpStateMatchesUpstream(t *testing.T) {
	raw, err := os.ReadFile("testdata/oracle_dump_state.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(raw), "Hamlib 4.6.2 2025-02-09T21:03:50Z SHA=870364 64-bit", HamlibVersion)
	h := newHarness(t, Config{})
	got := h.exchange(t, "\\chk_vfo\n\\dump_state\n")
	if got != want {
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range wl {
			if i >= len(gl) || gl[i] != wl[i] {
				t.Fatalf("dump_state line %d:\n got  %q\n want %q", i+1, at(gl, i), wl[i])
			}
		}
		t.Fatalf("dump_state differs in length")
	}
	// Without \chk_vfo on any connection the key=value block is omitted.
	h2 := newHarness(t, Config{})
	if out := h2.exchange(t, "\\dump_state\n"); strings.Contains(out, "done") || !strings.HasSuffix(out, "0x0\n0x0\n") {
		t.Fatalf("3.3-compatible dump_state expected, got tail %q", out[len(out)-40:])
	}
}

func bandMHz(hz uint64) uint64 { return hz / 1_000_000 }

func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return "<EOF>"
}

func TestFramingSetAndGet(t *testing.T) {
	h := newHarness(t, Config{})
	// netrigctl sends frequencies with decimals; set commands answer RPRT 0,
	// successful gets print values only.
	got := h.exchange(t, "F 145500000.000000\nf\nM USB 0\nm\n")
	want := "RPRT 0\n145500000\nRPRT 0\nUSB\n2300\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if f := h.fake.Current(); f.Freq != 145_500_000 || f.Mode != byte(civ.ModeUSB) {
		t.Fatalf("radio state %+v", f)
	}
}

func TestArgumentsSpanLinesAndPipelining(t *testing.T) {
	h := newHarness(t, Config{})
	// Upstream reads arguments as tokens, so they may follow on the next line,
	// and several commands may arrive in one write.
	got := h.exchange(t, "F\n146520000\nf\n\\set_freq 146550000\n\\get_freq\n")
	want := "RPRT 0\n146520000\nRPRT 0\n146550000\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestExtendedResponseProtocol(t *testing.T) {
	h := newHarness(t, Config{})
	cases := map[string]string{
		"+F 145000000\n":    "set_freq: 145000000\nRPRT 0\n",
		";F 145000000\n":    "set_freq: 145000000;RPRT 0\n",
		"|\\get_mode\n":     "get_mode:|Mode: FM|Passband: 15000|RPRT 0\n",
		"+\\get_level AF\n": "get_level: AF\n0.188235\nRPRT 0\n",
		"+T 1\n":            "set_ptt: 1\nRPRT -9\n",
		"+l FOO\n":          "get_level: FOO\nRPRT -1\n",
	}
	for in, want := range cases {
		if got := h.exchange(t, in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestVFOMode(t *testing.T) {
	h := newHarness(t, Config{VFOMode: true})
	// Hamlib vfo_fixup: without satellite mode Main/Sub mean VFO A/B of the
	// selected band, so Sub is 2 m VFO B here. A 70 cm frequency on it is
	// NAK'd by the radio (SUB holds 70 cm), and — like icom_set_freq — the
	// bands are exchanged and the frequency set again.
	got := h.exchange(t, "\\chk_vfo\nF Sub 145300000\nf Sub\nf Main\n+f Main\nF Sub 435300000\n")
	want := "1\nRPRT 0\n145300000\n146940000\nget_freq: Main\nFrequency: 146940000\nRPRT 0\nRPRT 0\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	h.fake.Snapshot(func(f *transport.FakeRig) {
		main := f.Bands[0].VFO[f.Bands[0].Cur]
		if main.Freq != 435_300_000 || bandMHz(f.Bands[1].VFO[0].Freq) != 146 {
			t.Fatalf("bands not exchanged: main=%+v sub=%+v", f.Bands[0].VFO, f.Bands[1].VFO)
		}
	})
	// set_vfo_opt toggles per connection.
	h2 := newHarness(t, Config{})
	if got := h2.exchange(t, "\\set_vfo_opt 1\n\\chk_vfo\nf VFOA\n"); got != "RPRT 0\n1\n146940000\n" {
		t.Fatalf("got %q", got)
	}
}

func TestPTTNeverReachesRadio(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "T 1\nT 0\n\\set_ptt 1\nt\nw \\0xFE\\0xFE\\0x60\\0xE0\\0x1C\\0x00\\0x01\\0xFD\n")
	want := "RPRT -9\nRPRT -9\nRPRT -9\n0\nRPRT -9\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	for _, fr := range h.frames() {
		if strings.HasPrefix(fr, "fe fe 60 e0 1c 00 0") {
			t.Fatalf("PTT write reached the radio: %s", fr)
		}
	}
	h.fake.Snapshot(func(f *transport.FakeRig) {
		if f.PTT {
			t.Fatal("radio keyed")
		}
	})
}

func TestUnknownLongCommandArgsAreNotExecuted(t *testing.T) {
	h := newHarness(t, Config{})
	// Upstream would parse "T 1" after an unknown \name as set_ptt; radio-ctl
	// discards the rest of the line.
	if got := h.exchange(t, "\\no_such_cmd T 1\nf\n"); got != "146940000\n" {
		t.Fatalf("got %q", got)
	}
}

func TestLockModeSuppressesModeChanges(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "\\set_lock_mode 1\n\\get_lock_mode\nM USB 0\nm\n\\set_lock_mode 0\n")
	want := "RPRT 0\n1\nRPRT 0\nRPRT 0\nFM\n15000\nRPRT 0\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	for _, fr := range h.frames() {
		if strings.HasPrefix(fr, "fe fe 60 e0 06") {
			t.Fatalf("mode change sent while locked: %s", fr)
		}
	}
}

func TestPasswordGate(t *testing.T) {
	h := newHarness(t, Config{Password: "s3cret"})
	sum := md5.Sum([]byte("s3cret"))
	good := hex.EncodeToString(sum[:])
	// Handshake commands pass; others need the password; wrong one is EPROTO.
	got := h.exchange(t, "\\chk_vfo\nf\n\\password nope\nf\n\\password "+good+"\nf\n")
	want := "0\nRPRT -19\nRPRT -8\nRPRT -19\nRPRT 0\n146940000\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestGpredictSatelliteSequence(t *testing.T) {
	h := newHarness(t, Config{})
	// Gpredict duplex: split on with TX Sub (-> SATMODE), then Doppler updates
	// on both VFOs through V/F pairs.
	got := h.exchange(t, "S 1 Sub\nV Sub\nF 435795000\nV Main\nF 145990000\ns\n\\get_func SATMODE\n")
	want := "RPRT 0\nRPRT 0\nRPRT 0\nRPRT 0\nRPRT 0\n1\nSub\n1\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	h.fake.Snapshot(func(f *transport.FakeRig) {
		if !f.SatMode || f.Bands[0].VFO[f.Bands[0].Cur].Freq != 145_990_000 || f.Bands[1].VFO[f.Bands[1].Cur].Freq != 435_795_000 {
			t.Fatalf("sat=%v main=%d sub=%d", f.SatMode, f.Bands[0].VFO[0].Freq, f.Bands[1].VFO[0].Freq)
		}
	})
}

func TestRepeaterCommands(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "R +\nO 5000000\no\nC 1000\nc\nC 1001\nU TONE 1\nu TONE\n\\set_ctcss_sql 1000\n\\get_ctcss_sql\n")
	want := "RPRT 0\nRPRT 0\n5000000\nRPRT 0\n1000\nRPRT -1\nRPRT 0\n1\nRPRT 0\n1000\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	want2 := []string{"fe fe 60 e0 0f 12 fd", "fe fe 60 e0 0d 00 00 05 fd"}
	fr := h.frames()
	if len(fr) < 2 || fr[0] != want2[0] || fr[1] != want2[1] {
		t.Fatalf("frames %q", fr)
	}
}

func TestLevelsAndFuncs(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "L AF 0.5\nl AF\nL KEYSPD 20\nl KEYSPD\nL STRENGTH 1\nL AF x\nU NB 1\nu NB\nu FOO\nU FOO 1\nL PREAMP 20\nl PREAMP\n")
	want := "RPRT 0\n0.498039\nRPRT 0\n20\nRPRT -11\nRPRT -1\nRPRT 0\n1\nRPRT -1\nRPRT -11\nRPRT 0\n20\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestMemoryAndOps(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "E 12\nG FROM_VFO\nG TUNE\nG FOO\ng STOP 0\ng PROG 0\ne\n")
	want := "RPRT 0\nRPRT 0\nRPRT -1\nRPRT -1\nRPRT 0\nRPRT -1\nRPRT -11\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	h.fake.Snapshot(func(f *transport.FakeRig) {
		if f.Mem[12].Freq != 146_940_000 {
			t.Fatalf("memory 12 = %+v", f.Mem[12])
		}
	})
}

func TestRawCIVPassthrough(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "w \\0xFE\\0xFE\\0x60\\0xE0\\0x03\\0xFD\n")
	want := "\\0xFE\\0xFE\\0xE0\\0x60\\0x03\\0x00\\0x00\\0x94\\0x46\\0x01\\0xFD 11\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestQuitAndComments(t *testing.T) {
	h := newHarness(t, Config{})
	if got := h.exchange(t, "# a comment f\nq\nf\n"); got != "RPRT 0\n" {
		t.Fatalf("got %q", got)
	}
}

func TestHelpListsCommands(t *testing.T) {
	u := usage()
	for _, want := range []string{"F: set_freq           (Frequency)", "?: chk_vfo", "Error codes and messages", "-9 - Command rejected by the rig"} {
		if !strings.Contains(u, want) {
			t.Errorf("usage missing %q", want)
		}
	}
}

func TestMaxClients(t *testing.T) {
	h := newHarness(t, Config{MaxClients: 1})
	c1, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	time.Sleep(50 * time.Millisecond)
	c2, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	c2.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c2.Read(make([]byte, 1)); err == nil {
		t.Fatal("second client was served")
	}
}

func TestDaemonAndInfoCommands(t *testing.T) {
	h := newHarness(t, Config{DevicePath: "/dev/ttyUSB0", Baud: 19200})
	cases := []struct{ in, want string }{
		{"\\get_vfo_info VFOA\n", "146940000\nFM\n15000\n0\n0\n"},
		{"+\\get_vfo_info VFOA\n", "get_vfo_info: VFOA\nFreq: 146940000\nMode: FM\nWidth: 15000\nSplit: 0\nSatMode: 0\nRPRT 0\n"},
		{"\\get_clock\n", "0000-00-00T00:00:00.000+00:00\nRPRT -4\n"},
		{"\\set_clock local\n", "RPRT -4\n"},
		{"\\set_clock garbage\n", "RPRT -1\n"},
		{"\\get_conf rig_pathname\n", "rig_pathname=/dev/ttyUSB0\n"},
		{"\\get_conf serial_speed\n", "serial_speed=19200\n"},
		{"\\get_conf nope\n", "RPRT -1\n"},
		{"\\set_conf timeout 500\n", "RPRT 0\n"},
		{"\\set_cache 250\n\\get_cache\n", "RPRT 0\n250\n"},
		{"\\set_twiddle 5\n\\get_twiddle\n", "RPRT 0\n5\n"},
		{"\\set_separator ;\n\\get_separator\n\\set_separator \\n\n", "RPRT 0\n0x3b\nRPRT 0\nRPRT 0\n"},
		{"\\pause 0\n\\pause x\n", "RPRT 0\nRPRT -1\n"},
		{"\\get_gpio GPIO1\n\\set_gpio 1 0\n", "1 (simulated)\nRPRT 0\n"},
		{"\\uplink 1\n\\test ?\n", "RPRT 0\ncw\nRPRT 0\n"},
		{"2 0.5 435000000 FM\n4 37500 435000000 FM\n2 0.5 28000000 USB\n", "37500\n0.500000\nRPRT -1\n"},
		{"\\get_mode_bandwidths CW\n", "Mode=CW\nNormal=2300Hz\nNarrow=600Hz\nWide=0HzRPRT 0\n"},
		{"n\nN ?\n", "RPRT -9\n1, 10, 50, 100, 100, 5000, 6250, 10000, 12500, 20000, 25000, 100000\nRPRT 0\n"},
		{"D 23\nD x\nd\n\\set_dcs_sql 23\n\\get_dcs_sql\n", "RPRT -11\nRPRT -1\nRPRT -11\nRPRT -11\nRPRT -11\n"},
		{"Y 1 0\ny 0\ny x\n", "RPRT -11\nRPRT -11\nRPRT -1\n"},
		{"\\stop_morse\n\\wait_morse\nb CQ CQ\n", "RPRT -11\nRPRT 0\nRPRT -11\n"},
		{"\\stream_caps\n+\\stream_caps\n", "RPRT -8\nstream_caps:\nRPRT -11\n"},
		{"P ?\np ?\nP FOO 1\n", "\nRPRT 0\n\nRPRT -1\n"},
		{"V VFOB\nV ?\nV nope\n", "RPRT 0\nVFOA VFOB SubA SubB MainA MainB Sub Main MEM \nRPRT 0\nRPRT -1\n"},
	}
	for _, c := range cases {
		if got := h.exchange(t, c.in); got != c.want {
			t.Errorf("%q:\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}

func TestRigInfoAndChannel(t *testing.T) {
	h := newHarness(t, Config{})
	out := h.exchange(t, "\\client_version 2.0\n\\get_rig_info\n")
	for _, want := range []string{"2.0\nRPRT 0\n", "VFO=VFOA Freq=146940000 Mode=FM Width=15000 RX=1 TX=1\n", "Rig=IC-910\nApp=2.0\n", "Model=3044\nCRC=0x"} {
		if !strings.Contains(out, want) {
			t.Errorf("rig_info missing %q in %q", want, out)
		}
	}
	out = h.exchange(t, "h 1 1\n")
	for _, want := range []string{"Channel: 1, Name: ''\nVFO: MEM", "Freq:   146.9400000 MHz\tMode:   FM\tWidth:   15.0000 kHz", "CTCSS: 88.5Hz", " AF: 18.8235%", "RPRT 0\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("get_channel missing %q in %q", want, out)
		}
	}
	if got := h.exchange(t, "H 5\nH 200\n"); got != "RPRT -4\nRPRT -2\n" {
		t.Fatalf("set_channel %q", got)
	}
}

func TestSplitFamily(t *testing.T) {
	h := newHarness(t, Config{})
	got := h.exchange(t, "S 1 VFOB\ns\nI 145100000\ni\nX USB 0\nx\nK 145200000 FM 0\nk\nS 0 VFOB\ns\n")
	want := "RPRT 0\n1\nVFOB\nRPRT 0\n145100000\nRPRT 0\nUSB\n2300\nRPRT 0\n145200000\nFM\n15000\nRPRT 0\n0\nVFOB\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	h.fake.Snapshot(func(f *transport.FakeRig) {
		// Split is off again; VFO B kept the last TX frequency, VFO A the RX one.
		if f.Split || f.Bands[0].VFO[1].Freq != 145_200_000 || f.Bands[0].VFO[0].Freq != 146_940_000 {
			t.Fatalf("A=%d B=%d", f.Bands[0].VFO[0].Freq, f.Bands[0].VFO[1].Freq)
		}
	})
}
