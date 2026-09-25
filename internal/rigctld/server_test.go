package rigctld

import (
	"bufio"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// stubRig is a plain recording fake for rig.Command — deliberately NOT
// transport.FakeRig: wire tests want canned values and call capture without
// CI-V emulation. Unimplemented methods return zero + nil (or
// ErrNotImplemented where the surface maps it to ENIMPL).
type stubRig struct {
	mu    sync.Mutex
	calls []string

	getFreqHz  uint64
	getFreqErr error
	setFreqErr error
	setPTT     func(on bool) error
	getPTTOn   bool
	dcdOn      bool
	dcsCode    int
	mode       civ.Mode
	passband   int
}

func (s *stubRig) record(parts ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, strings.Join(parts, " "))
}

func (s *stubRig) callsList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.calls))
	copy(out, s.calls)
	return out
}

// calledAny reports whether every one of the given method names appears in the
// recorded call log (order-independent).
func (s *stubRig) calledAny(names ...string) bool {
	list := s.callsList()
	for _, want := range names {
		found := false
		for _, c := range list {
			if strings.HasPrefix(c, want) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// rig.Command — the methods the T7 dispatcher wires.
func (s *stubRig) GetFreq(vfo rig.VFO) (uint64, error) {
	s.record("GetFreq", vfo.String())
	if s.getFreqErr != nil {
		return 0, s.getFreqErr
	}
	return s.getFreqHz, nil
}

func (s *stubRig) SetFreq(vfo rig.VFO, hz uint64) error {
	s.record("SetFreq", vfo.String(), strconv.FormatUint(hz, 10))
	return s.setFreqErr
}

func (s *stubRig) GetMode(vfo rig.VFO) (civ.Mode, int, error) {
	s.record("GetMode", vfo.String())
	return s.mode, s.passband, nil
}

func (s *stubRig) SetMode(vfo rig.VFO, m civ.Mode, pb int) error {
	s.record("SetMode", vfo.String(), m.String(), strconv.Itoa(pb))
	return nil
}

func (s *stubRig) SetPTT(on bool) error {
	s.record("SetPTT", strconv.FormatBool(on))
	if s.setPTT != nil {
		return s.setPTT(on)
	}
	return nil
}

func (s *stubRig) GetPTT() (bool, error) {
	s.record("GetPTT")
	return s.getPTTOn, nil
}

func (s *stubRig) GetDCD() (bool, error) {
	s.record("GetDCD")
	return s.dcdOn, nil
}

// rig.Command — methods not wired in T7: zero-value stubs.
func (s *stubRig) GetVFO() (rig.VFO, error)              { return rig.VFOMain, nil }
func (s *stubRig) SetVFO(v rig.VFO) error                { return nil }
func (s *stubRig) XCHG() error                           { return nil }
func (s *stubRig) GetSplit() (rig.SplitMode, error)      { return 0, nil }
func (s *stubRig) SetSplit(m rig.SplitMode) error        { return nil }
func (s *stubRig) GetRIT() (int, error)                  { return 0, nil }
func (s *stubRig) SetRIT(hz int) error                   { return nil }
func (s *stubRig) GetXIT() (int, error)                  { return 0, nil }
func (s *stubRig) SetXIT(hz int) error                   { return nil }
func (s *stubRig) GetAnt() (int, error)                  { return 0, nil }
func (s *stubRig) SetAnt(n int) error                    { return nil }
func (s *stubRig) GetAtt() (int, error)                  { return 0, nil }
func (s *stubRig) SetAtt(dB int) error                   { return nil }
func (s *stubRig) GetFunc(f rig.Func) (bool, error)      { return false, nil }
func (s *stubRig) SetFunc(f rig.Func, on bool) error     { return nil }
func (s *stubRig) GetLevel(l rig.Level) (int, error)     { return 0, nil }
func (s *stubRig) SetLevel(l rig.Level, v int) error     { return nil }
func (s *stubRig) GetMeter(m rig.Meter) (int, error)     { return 0, nil }
func (s *stubRig) GetCTCSS() (float64, error)            { return 0, nil }
func (s *stubRig) SetCTCSS(tone float64) error           { return nil }
func (s *stubRig) SetCTCSSSQL(on bool) error             { return nil }
func (s *stubRig) GetDCS() (int, error)                  { s.record("GetDCS"); return s.dcsCode, nil }
func (s *stubRig) SetDCS(code int) error                 { s.record("SetDCS"); s.dcsCode = code; return nil }
func (s *stubRig) SetRptrShift(sh rig.Shift) error       { return nil }
func (s *stubRig) GetRptrOffs() (int, error)             { return 0, nil }
func (s *stubRig) SetRptrOffs(hz int) error              { return nil }
func (s *stubRig) GetMem() (int, error)                  { return 0, nil }
func (s *stubRig) SetMem(n int) error                    { return nil }
func (s *stubRig) WriteMem() error                       { return nil }
func (s *stubRig) Mem2VFO() error                        { return nil }
func (s *stubRig) ClearMem() error                       { return nil }
func (s *stubRig) ReadMem(n int) (rig.MemEntry, error)   { return rig.MemEntry{Channel: n}, nil }
func (s *stubRig) WriteMemEntry(n int, e rig.MemEntry) error {
	s.record("WriteMemEntry")
	return nil
}
func (s *stubRig) MemoryTable() []rig.MemEntry          { return nil }
func (s *stubRig) ClearMemChannel(n int, confirm bool) error {
	if !confirm {
		return errors.New("confirm required")
	}
	return nil
}
func (s *stubRig) Scan(op rig.ScanOp) error              { return nil }
func (s *stubRig) VFOOp(op rig.VFOOp) error              { return nil }
func (s *stubRig) GetPower() (rig.PowerState, error)     { return 0, nil }
func (s *stubRig) SetPower(p rig.PowerState) error       { return nil }
func (s *stubRig) SendMorse(str string) error            { return nil }
func (s *stubRig) SendDTMF(d string) error               { return rig.ErrNotImplemented }
func (s *stubRig) Reset() error                          { return rig.ErrNotImplemented }
func (s *stubRig) GetSatMode() (bool, error)             { return false, nil }
func (s *stubRig) SetSatMode(on bool) error              { return nil }
func (s *stubRig) SetSatMem(n int) error                 { return nil }
func (s *stubRig) ReadSatMem(n int) (rig.SatMem, error)  { return rig.SatMem{}, rig.ErrNotImplemented }
func (s *stubRig) WriteSatMem(n int, m rig.SatMem) error { return rig.ErrNotImplemented }
func (s *stubRig) SetSatellitePair(p rig.SatellitePair) error {
	s.record("SetSatellitePair")
	return nil
}
func (s *stubRig) GetSatellitePair() (rig.SatellitePair, error) { return rig.SatellitePair{}, nil }
func (s *stubRig) GetBandScope() (bool, error)           { return false, nil }
func (s *stubRig) SetBandScope(on bool) error            { return nil }
func (s *stubRig) SetSweepInterval(sec int) error        { return nil }
func (s *stubRig) GetSweepInterval() (int, error)        { return 0, nil }
func (s *stubRig) SetVoxDelay(ms int) error              { return nil }
func (s *stubRig) GetVoxDelay() (int, error)             { return 0, nil }
func (s *stubRig) SetModeMapQuirk(on bool) error         { return nil }
func (s *stubRig) GetModeMapQuirk() (bool, error)        { return false, nil }

// Split family + tuning step + transceive (added to rig.Command in T9).
func (s *stubRig) SetSplitVFO(on bool, v rig.VFO) error  { s.record("SetSplitVFO"); return nil }
func (s *stubRig) GetSplitVFO() (bool, rig.VFO, error)   { return false, rig.VFOMain, nil }
func (s *stubRig) SetSplitFreq(hz uint64) error          { s.record("SetSplitFreq"); return nil }
func (s *stubRig) GetSplitFreq() (uint64, error)         { return 0, nil }
func (s *stubRig) SetSplitMode(m civ.Mode, pb int) error { s.record("SetSplitMode"); return nil }
func (s *stubRig) GetSplitMode() (civ.Mode, int, error)  { return civ.ModeUSB, -1, nil }
func (s *stubRig) SetTrn(on bool) error                  { s.record("SetTrn"); return nil }
func (s *stubRig) GetTrn() (bool, error)                 { return true, nil }
func (s *stubRig) SetTS(hz int) error                    { s.record("SetTS"); return nil }
func (s *stubRig) GetTS() (int, error)                   { return 100, nil }

var _ rig.Command = (*stubRig)(nil)

// fakeStateful satisfies rig.Stateful over the stub for caps lookups.
type fakeStateful struct{ *stubRig }

func (f fakeStateful) Caps() rig.Caps                { return rig.IC910Caps() }
func (f fakeStateful) Resync() error                 { return nil }
func (f fakeStateful) StateSnapshot() map[string]any { return nil }
func (f fakeStateful) Bus() *rig.Bus                 { return nil }

var _ rig.Stateful = fakeStateful{}

// --- wire test harness -----------------------------------------------------

type wireClient struct {
	t        *testing.T
	conn     net.Conn
	r        *bufio.Reader
	deadline time.Duration
}

// startServer runs a rigctld Server on 127.0.0.1:0 (ephemeral port) and
// returns the client address plus cleanup.
func startServer(t *testing.T, stub *stubRig, cfg Config) (string, func()) {
	t.Helper()
	srv := New(stub, fakeStateful{stub}, cfg)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()

	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.serve(ln)
	}()

	cleanup := func() {
		srv.Close()
		<-done
	}
	return addr, cleanup
}

func dial(t *testing.T, addr string) *wireClient {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	// 400 ms is ample for a local reply (arrives in <1 ms) while keeping the
	// suite fast; the deadline only bounds the "no more lines" read.
	return &wireClient{t: t, conn: conn, r: bufio.NewReader(conn), deadline: 400 * time.Millisecond}
}

// send writes one LF-terminated line and returns the reply lines (up to EOF
// or a read deadline). expectReply=false asserts NO bytes arrive.
func (c *wireClient) send(line string) []string {
	c.t.Helper()
	if _, err := c.conn.Write([]byte(line + "\n")); err != nil {
		c.t.Fatalf("write %q: %v", line, err)
	}
	return c.readLines()
}

func (c *wireClient) readLines() []string {
	c.t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(c.deadline))
	var lines []string
	for {
		l, err := c.r.ReadString('\n')
		if len(l) > 0 {
			lines = append(lines, strings.TrimRight(l, "\r\n"))
		}
		if err != nil {
			break
		}
	}
	return lines
}

// sendSilent asserts the server replies with nothing (unknown command /
// comment): read until the deadline, expect zero bytes.
func (c *wireClient) sendSilent(line string) {
	c.t.Helper()
	if _, err := c.conn.Write([]byte(line + "\n")); err != nil {
		c.t.Fatalf("write %q: %v", line, err)
	}
	c.conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	l, err := c.r.ReadString('\n')
	if len(l) > 0 {
		c.t.Fatalf("expected no reply for %q, got %q (err=%v)", line, l, err)
	}
	if err == nil {
		c.t.Fatalf("expected timeout/EOF for silent line %q", line)
	}
}

func (c *wireClient) close() { c.conn.Close() }

// --- tests ------------------------------------------------------------------

func TestWireGetSetFreq(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000, mode: civ.ModeUSB}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("f")
	if len(got) != 2 || got[0] != "145000000" || got[1] != "RPRT 0" {
		t.Fatalf("get_freq = %q, want [145000000 RPRT 0]", got)
	}

	got = c.send("F 146000000")
	if len(got) != 1 || got[0] != "RPRT 0" {
		t.Fatalf("set_freq = %q, want [RPRT 0]", got)
	}
	calls := stub.callsList()
	found := false
	for _, call := range calls {
		if strings.HasPrefix(call, "SetFreq MAIN 146000000") {
			found = true
		}
	}
	if !found {
		t.Fatalf("stub calls %v missing SetFreq MAIN 146000000", calls)
	}
}

func TestWireSetPTTBlocked(t *testing.T) {
	stub := &stubRig{setPTT: func(bool) error { return &rig.ErrPTTBlocked{Reason: "test block"} }}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("T 1")
	if len(got) != 1 || got[0] != "RPRT -9" {
		t.Fatalf("blocked set_ptt = %q, want [RPRT -9]", got)
	}
}

func TestWireUnknownCommandSilent(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()
	c.sendSilent("bogus_command 123")
}

func TestWireCommentSilent(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()
	c.sendSilent("# this is a comment")
}

func TestWireHelpNoRPRT(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("?")
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "Commands") {
		t.Fatalf("help = %q, want help block", got)
	}
	for _, l := range got {
		if strings.HasPrefix(l, "RPRT") || l == "OK" {
			t.Fatalf("help must not carry RPRT/OK terminator, got %q in %v", l, got)
		}
	}
}

func TestWireLegacyResponses(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000, setPTT: func(bool) error { return &rig.ErrPTTBlocked{} }}
	addr, cleanup := startServer(t, stub, Config{LegacyResponses: true})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("f")
	if len(got) != 2 || got[0] != "145000000" || got[1] != "OK" {
		t.Fatalf("legacy get_freq = %q, want [145000000 OK]", got)
	}

	got = c.send("T 1")
	if len(got) != 1 || got[0] != "ERR 9" {
		t.Fatalf("legacy blocked set_ptt = %q, want [ERR 9]", got)
	}
}

func TestWireERPPlus(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("+f")
	if len(got) != 2 || got[0] != "freq: 145000000" || got[1] != "RPRT 0" {
		t.Fatalf("ERP + get_freq = %q, want [freq: 145000000 RPRT 0]", got)
	}
}

func TestWireERPSemicolon(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send(";f")
	if len(got) != 2 || got[0] != "freq: 145000000;" || got[1] != "RPRT 0" {
		t.Fatalf("ERP ; get_freq = %q, want [freq: 145000000; RPRT 0]", got)
	}
}

func TestWireCRLFInput(t *testing.T) {
	stub := &stubRig{getFreqHz: 70000000}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()
	if _, err := c.conn.Write([]byte("f\r\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := c.readLines()
	if len(got) != 2 || got[0] != "70000000" || got[1] != "RPRT 0" {
		t.Fatalf("CRLF get_freq = %q, want [70000000 RPRT 0]", got)
	}
}

func TestWireSetFreqInvalidArg(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("F notahz")
	if len(got) != 1 || got[0] != "RPRT -1" {
		t.Fatalf("invalid set_freq = %q, want [RPRT -1]", got)
	}
}

func TestWireChkVFO(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("\\chk_vfo")
	if len(got) != 1 || got[0] != "0" {
		t.Fatalf("chk_vfo = %q, want [0]", got)
	}
}

func TestWireHamlibAndClientVersion(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("\\hamlib_version")
	if len(got) != 2 || !strings.Contains(got[0], "5.0.3") || got[1] != "RPRT 0" {
		t.Fatalf("hamlib_version = %q, want [<version> RPRT 0]", got)
	}

	got = c.send("\\client_version")
	if len(got) != 2 || got[0] != "1" || got[1] != "RPRT 0" {
		t.Fatalf("client_version = %q, want [1 RPRT 0]", got)
	}
}

func TestWireGetModeAndSetMode(t *testing.T) {
	stub := &stubRig{mode: civ.ModeUSB, passband: -1}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("m")
	if len(got) != 2 || got[0] != "USB -1" || got[1] != "RPRT 0" {
		t.Fatalf("get_mode = %q, want [USB -1 RPRT 0]", got)
	}

	got = c.send("M CW")
	if len(got) != 1 || got[0] != "RPRT 0" {
		t.Fatalf("set_mode = %q, want [RPRT 0]", got)
	}
	var found bool
	for _, call := range stub.callsList() {
		if strings.HasPrefix(call, "SetMode MAIN CW") {
			found = true
		}
	}
	if !found {
		t.Fatalf("stub calls %v missing SetMode MAIN CW", stub.callsList())
	}

	// Mode not in caps (AM is not an IC-910 mode) → EINVAL, no wire traffic.
	got = c.send("M AM")
	if len(got) != 1 || got[0] != "RPRT -1" {
		t.Fatalf("set_mode AM = %q, want [RPRT -1]", got)
	}
}

func TestWireGetPTTAndDCD(t *testing.T) {
	stub := &stubRig{getPTTOn: true, dcdOn: false}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("t")
	if len(got) != 2 || got[0] != "1" || got[1] != "RPRT 0" {
		t.Fatalf("get_ptt = %q, want [1 RPRT 0]", got)
	}

	got = c.send("\x8b")
	if len(got) != 2 || got[0] != "0" || got[1] != "RPRT 0" {
		t.Fatalf("get_dcd = %q, want [0 RPRT 0]", got)
	}
}

// TestWireFullCommandTable exercises the T9 command bindings over the wire:
// set commands ack RPRT 0, get commands emit a value line + RPRT 0, and
// unsupported ops (bank, dcs_sql, recv_dtmf) return ENIMPL (-4).
func TestWireFullCommandTable(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	// set commands -> RPRT 0.
	for _, line := range []string{"V MAIN", "J 1000", "Z -500", "S ON", "I 435000000",
		"X USB", "N 100", "L RF 20", "U VOX ON", "R DUP+", "O 6000000", "C 88.5",
		"Y 2", "\x87 ON", "E 12", "b SO", "A 1", "D 45", "H 12", "T 0"} {
		if got := c.send(line); len(got) != 1 || got[0] != "RPRT 0" {
			t.Fatalf("set %q = %q, want [RPRT 0]", line, got)
		}
	}

	// get commands -> value + RPRT 0.
	if got := c.send("v"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_vfo = %q", got)
	}
	if got := c.send("j"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_rit = %q", got)
	}
	if got := c.send("l RF"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_level = %q", got)
	}
	if got := c.send("u VOX"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_func = %q", got)
	}
	if got := c.send("c"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_ctcss = %q", got)
	}
	if got := c.send("y"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_ant = %q", got)
	}
	if got := c.send("\x88"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_powerstat = %q", got)
	}
	if got := c.send("e"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_mem = %q", got)
	}

	// unsupported -> ENIMPL (-4).
	for _, line := range []string{"B 1", "\x93", "\x8a", "2 1.0 145000000 USB"} {
		if got := c.send(line); len(got) != 1 || got[0] != "RPRT -4" {
			t.Fatalf("unsupported %q = %q, want [RPRT -4]", line, got)
		}
	}

	// spot-check the stub actually received a few of the set calls (the ones
	// whose stub methods record).
	if !stub.calledAny("SetSplitVFO", "SetTS", "SetTrn", "SetDCS") {
		t.Fatalf("stub did not record expected set calls; got %v", stub.calls)
	}
}

// TestWirePasswordGate verifies the per-connection password gate (off by
// default; when on, non-exempt commands -> RPRT -19 until \password matches).
func TestWirePasswordGate(t *testing.T) {
	// md5("secret") = 5eb63bbbe01eeed093cb22bb8f5acdc3
	digest, _ := parseMD5("5eb63bbbe01eeed093cb22bb8f5acdc3")
	stub := &stubRig{getFreqHz: 145000000}
	addr, cleanup := startServer(t, stub, Config{PasswordMode: true, PasswordMD5: digest})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	// Before auth: get_freq (non-exempt) is rejected with ESECURITY (-19).
	if got := c.send("f"); len(got) != 1 || got[0] != "RPRT -19" {
		t.Fatalf("pre-auth get_freq = %q, want [RPRT -19]", got)
	}
	// chk_vfo is exempt: works without auth.
	if got := c.send("\\chk_vfo"); len(got) != 1 || got[0] != "0" {
		t.Fatalf("exempt chk_vfo = %q, want [0]", got)
	}
	// Wrong password -> -19.
	if got := c.send("\\password 00000000000000000000000000000000"); len(got) != 1 || got[0] != "RPRT -19" {
		t.Fatalf("wrong password = %q, want [RPRT -19]", got)
	}
	// Correct password -> RPRT 0, then get_freq works.
	if got := c.send("\\password 5eb63bbbe01eeed093cb22bb8f5acdc3"); len(got) != 1 || got[0] != "RPRT 0" {
		t.Fatalf("correct password = %q, want [RPRT 0]", got)
	}
	if got := c.send("f"); len(got) != 2 || got[0] != "145000000" || got[1] != "RPRT 0" {
		t.Fatalf("post-auth get_freq = %q, want [145000000 RPRT 0]", got)
	}
}

// TestWireLockMode verifies \set_lock_mode suppresses set_mode only (freq still works).
func TestWireLockMode(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	if got := c.send("\\set_lock_mode 1"); len(got) != 1 || got[0] != "RPRT 0" {
		t.Fatalf("set_lock_mode = %q", got)
	}
	// set_mode now suppressed -> EACCESS (-22); freq unaffected.
	if got := c.send("M USB"); len(got) != 1 || got[0] != "RPRT -22" {
		t.Fatalf("locked set_mode = %q, want [RPRT -22]", got)
	}
	if got := c.send("F 146000000"); len(got) != 1 || got[0] != "RPRT 0" {
		t.Fatalf("locked set_freq = %q, want [RPRT 0]", got)
	}
	if got := c.send("\\get_lock_mode"); len(got) != 2 || got[0] != "1" || got[1] != "RPRT 0" {
		t.Fatalf("get_lock_mode = %q, want [1 RPRT 0]", got)
	}
}

// TestWireDaemonOps exercises the no-op/info daemon ops and streaming ENIMPL.
func TestWireDaemonOps(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	for _, line := range []string{"\\pause 0", "\\set_cache 100", "\\set_twiddle 5",
		"\\set_separator ", "\\set_vfo_opt 1"} {
		if got := c.send(line); len(got) != 1 || got[0] != "RPRT 0" {
			t.Fatalf("daemon op %q = %q, want [RPRT 0]", line, got)
		}
	}
	if got := c.send("\\get_cache"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_cache = %q", got)
	}
	if got := c.send("\\get_twiddle"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_twiddle = %q", got)
	}
	if got := c.send("\\get_modes"); len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("get_modes = %q", got)
	}
	// streaming (raw byte 0xb0) -> ENIMPL (-4).
	if got := c.send("\xb0"); len(got) != 1 || got[0] != "RPRT -4" {
		t.Fatalf("streaming = %q, want [RPRT -4]", got)
	}
}

// TestWireParityLetters pins the rigctl short-form letter bindings against the
// authoritative Hamlib table (rigctl_parse.c): P/p=parm (ENIMPL on IC-910),
// D/d=dcs_code, T/t=ptt. Guards against the earlier p/P=ptt and d=dcd mistakes.
func TestWireParityLetters(t *testing.T) {
	stub := &stubRig{dcsCode: 23}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	// p/P = get/set_parm -> ENIMPL (-4) on IC-910 (no parms).
	if got := c.send("p NB 1"); len(got) != 1 || got[0] != "RPRT -4" {
		t.Fatalf("get_parm = %q, want [RPRT -4]", got)
	}
	// d = get_dcs_code -> the code value + RPRT 0.
	if got := c.send("d"); len(got) != 2 || got[0] != "23" || got[1] != "RPRT 0" {
		t.Fatalf("get_dcs_code = %q, want [23 RPRT 0]", got)
	}
	// D = set_dcs_code -> RPRT 0 (stub accepts).
	if got := c.send("D 45"); len(got) != 1 || got[0] != "RPRT 0" {
		t.Fatalf("set_dcs_code = %q, want [RPRT 0]", got)
	}
}

func TestWireDumpStateAfterChkVFO(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	if got := c.send("\\chk_vfo"); len(got) != 1 || got[0] != "0" {
		t.Fatalf("chk_vfo = %q, want [0]", got)
	}

	ds := c.send("\\dump_state")
	if len(ds) == 0 {
		t.Fatal("dump_state: no reply lines")
	}
	if ds[0] != "1" {
		t.Fatalf("dump_state first line = %q, want \"1\"", ds[0])
	}
	if ds[len(ds)-1] != "done" {
		t.Fatalf("dump_state last line = %q, want \"done\" (lines=%d)", ds[len(ds)-1], len(ds))
	}
	joined := strings.Join(ds, "\n")
	for _, want := range []string{
		"3044",
		"144000000 148000000 0x2e 0 0 0xff 0x0", // RX band 1
		"430000000 450000000 0x2e 0 0 0xff 0x0",   // RX band 2
		"1240000000 1300000000 0x2e 0 0 0xff 0x0",  // RX band 3
		"144000000 148000000 0x2e 5 100 0xff 0x0",  // TX band 1 (mW window)
		"vfo_ops=0x1f",
		"targetable_vfo=0x0",
		"timeout=1000",
		"rigctld_version=5.0.3",
		"ctcss_list= 67.0 69.3",
		"hamlib_version=5.0.3",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("dump_state missing %q in:\n%s", want, joined)
		}
	}

	// The no-chk_vfo gate is per-connection: a fresh connection must NOT see
	// the key=value block even though another connection ran \chk_vfo.
	fresh := dial(t, addr)
	defer fresh.close()
	fdl := fresh.send("\\dump_state")
	if strings.Contains(strings.Join(fdl, "\n"), "vfo_ops=") {
		t.Fatalf("fresh-connection dump_state must omit the key=value block:\n%v", fdl)
	}
	// Ungated output ends at has_set_parm (0x0) — no `done` line.
	if fdl[len(fdl)-1] != "0x0" {
		t.Fatalf("ungated dump_state last line = %q, want 0x0 (has_set_parm)", fdl[len(fdl)-1])
	}
	for _, l := range fdl {
		if l == "done" || strings.HasPrefix(l, "vfo_ops=") || strings.HasPrefix(l, "ctcss_list=") {
			t.Fatalf("ungated dump_state must not contain %q", l)
		}
	}
}

func TestWireDumpCaps(t *testing.T) {
	stub := &stubRig{}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	got := c.send("\\dump_caps")
	if len(got) < 2 {
		t.Fatalf("dump_caps = %q, want caps text + RPRT 0", got)
	}
	if got[len(got)-1] != "RPRT 0" {
		t.Fatalf("dump_caps terminator = %q, want RPRT 0", got[len(got)-1])
	}
	capsText := strings.Join(got[:len(got)-1], "\n")
	if len(capsText) == 0 {
		t.Fatal("dump_caps returned empty caps text")
	}
	for _, want := range []string{"IC-910", "FREQ_RANGES", "VFO_SET", "TIMEOUT: 1000 ms"} {
		if !strings.Contains(capsText, want) {
			t.Fatalf("dump_caps missing %q in:\n%s", want, capsText)
		}
	}
}

func TestWireVFOTokenAccepted(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000}
	addr, cleanup := startServer(t, stub, Config{})
	defer cleanup()

	c := dial(t, addr)
	defer c.close()

	// VFO-mode token after the command (A/B/MAIN/SUB/MEM) is honored.
	for _, vfo := range []string{"A", "B", "MAIN", "SUB", "MEM"} {
		got := c.send("f " + vfo)
		if len(got) != 2 || got[0] != "145000000" || got[1] != "RPRT 0" {
			t.Fatalf("get_freq %s = %q, want [145000000 RPRT 0]", vfo, got)
		}
	}
}

func TestWireMaxClientsCap(t *testing.T) {
	stub := &stubRig{getFreqHz: 145000000}
	addr, cleanup := startServer(t, stub, Config{MaxClients: 1})
	defer cleanup()

	first := dial(t, addr)
	got := first.send("f")
	if len(got) != 2 || got[1] != "RPRT 0" {
		t.Fatalf("first client get_freq = %q", got)
	}

	// Second connection must be rejected with a clean close (no reply).
	second, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial second: %v", err)
	}
	defer second.Close()
	second.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	buf := make([]byte, 64)
	n, rerr := second.Read(buf)
	if n > 0 {
		t.Fatalf("over-cap client got %d bytes %q, want clean close", n, buf[:n])
	}
	if rerr == nil || !errors.Is(rerr, io.EOF) {
		t.Fatalf("over-cap client read err = %v, want EOF (clean close)", rerr)
	}

	first.close()
}
