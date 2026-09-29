package rig

import (
	"errors"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// newTestRig builds a Rig over a FakeRig with PTT allowed (test default).
func newTestRig(t *testing.T) (*Rig, *transport.FakeRig) {
	t.Helper()
	fr := transport.NewFakeRig()
	r, err := New(Config{Transport: fr, EnableEvents: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, fr
}

func TestFreqRoundTrip(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetFreq(VFOMain, 145000000); err != nil {
		t.Fatalf("SetFreq: %v", err)
	}
	got, err := r.GetFreq(VFOMain)
	if err != nil {
		t.Fatalf("GetFreq: %v", err)
	}
	if got != 145000000 {
		t.Fatalf("freq = %d, want 145000000", got)
	}
}

func TestModeRoundTrip(t *testing.T) {
	r, _ := newTestRig(t)
	for _, m := range []civ.Mode{civ.ModeUSB, civ.ModeCW, civ.ModeFM} {
		if err := r.SetMode(VFOMain, m, civ.PassbandOmit); err != nil {
			t.Fatalf("SetMode(%v): %v", m, err)
		}
		got, _, err := r.GetMode(VFOMain)
		if err != nil {
			t.Fatalf("GetMode: %v", err)
		}
		if got != m {
			t.Fatalf("mode = %d, want %d", got, m)
		}
	}
}

func TestVFOSelectAndXchg(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetVFO(VFOMain); err != nil {
		t.Fatalf("SetVFO(MAIN): %v", err)
	}
	v, _ := r.GetVFO()
	if v != VFOMain {
		t.Fatalf("active VFO = %v, want MAIN", v)
	}
	if err := r.XCHG(); err != nil {
		t.Fatalf("XCHG: %v", err)
	}
	v, _ = r.GetVFO()
	if v != VFOSub {
		t.Fatalf("after XCHG active VFO = %v, want SUB", v)
	}
}

func TestPTTAllowed(t *testing.T) {
	r, fr := newTestRig(t)
	if err := r.SetPTT(true); err != nil {
		t.Fatalf("SetPTT(true): %v", err)
	}
	if !fr.PTT {
		t.Fatal("FakeRig PTT not set")
	}
	on, _ := r.GetPTT()
	if !on {
		t.Fatal("GetPTT = false, want true")
	}
}

func TestPTTBlocked(t *testing.T) {
	fr := transport.NewFakeRig()
	r, err := New(Config{Transport: fr, PTTPolicy: PTTBlock})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()

	err = r.SetPTT(true)
	if err == nil {
		t.Fatal("SetPTT should be blocked")
	}
	var blocked *ErrPTTBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected ErrPTTBlocked, got %v", err)
	}
	if fr.PTT {
		t.Fatal("FakeRig PTT must not change when policy blocks")
	}
	on, _ := r.GetPTT()
	if on {
		t.Fatal("cache PTT must stay false when blocked")
	}
}

func TestDCDRead(t *testing.T) {
	r, fr := newTestRig(t)
	// DCD is modeled as the squelch-condition meter (C_RD_SQSM S_METER_SQL).
	fr.SetMeter(civ.S_METER_SQL, 1)
	dcd, err := r.GetDCD()
	if err != nil {
		t.Fatalf("GetDCD: %v", err)
	}
	if !dcd {
		t.Fatal("DCD = false, want true")
	}
}

func TestSplitAndAntenna(t *testing.T) {
	r, fr := newTestRig(t)
	if err := r.SetSplit(SplitDupPos); err != nil {
		t.Fatalf("SetSplit: %v", err)
	}
	got, _ := r.GetSplit()
	if got != SplitDupPos {
		t.Fatalf("split = %v, want DupPos", got)
	}
	if err := r.SetAnt(2); err != nil {
		t.Fatalf("SetAnt: %v", err)
	}
	if fr.Ant != civ.S_ANT_2 {
		t.Fatalf("FakeRig ant = %d, want %d", fr.Ant, civ.S_ANT_2)
	}
}

func TestFuncLevelMeter(t *testing.T) {
	r, fr := newTestRig(t)
	if err := r.SetFunc(FuncVOX, true); err != nil {
		t.Fatalf("SetFunc(VOX): %v", err)
	}
	if !fr.Funcs[civ.S_FUNC_VOX] {
		t.Fatal("FakeRig VOX func not set")
	}
	if err := r.SetLevel(LvlRF, 20); err != nil {
		t.Fatalf("SetLevel(RF): %v", err)
	}
	if fr.Levels[civ.S_LV_RF] != 20 {
		t.Fatalf("FakeRig RF level = %d, want 20", fr.Levels[civ.S_LV_RF])
	}

	fr.SetMeter(civ.S_METER_SWR, 7)
	v, err := r.GetMeter(MeterSWR)
	if err != nil {
		t.Fatalf("GetMeter(SWR): %v", err)
	}
	if v != 7 {
		t.Fatalf("SWR meter = %d, want 7", v)
	}
}

func TestToneAndDCS(t *testing.T) {
	r, fr := newTestRig(t)
	if err := r.SetCTCSS(88.5); err != nil {
		t.Fatalf("SetCTCSS: %v", err)
	}
	if fr.Tone != 885 { // 88.5 Hz in 0.1 Hz units.
		t.Fatalf("FakeRig tone = %d, want 885", fr.Tone)
	}
	if err := r.SetDCS(23); err != nil {
		t.Fatalf("SetDCS: %v", err)
	}
	if !fr.ToneDTCS || fr.Tone != 23 {
		t.Fatalf("FakeRig DCS = dtcs=%v code=%d, want true/23", fr.ToneDTCS, fr.Tone)
	}
}

func TestMemoryOps(t *testing.T) {
	r, fr := newTestRig(t)
	if err := r.SetMem(12); err != nil {
		t.Fatalf("SetMem: %v", err)
	}
	if fr.MemCh != 12 {
		t.Fatalf("FakeRig mem = %d, want 12", fr.MemCh)
	}
	for _, op := range []func() error{r.WriteMem, r.Mem2VFO, r.ClearMem} {
		if err := op(); err != nil {
			t.Fatalf("memory op: %v", err)
		}
	}
	if err := r.SetMem(500); err == nil {
		t.Fatal("SetMem(500) should be out of range")
	}
}

func TestScanPowerMorse(t *testing.T) {
	r, fr := newTestRig(t)
	if err := r.Scan(ScanStartMem); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if err := r.SetPower(PwrOff); err != nil {
		t.Fatalf("SetPower: %v", err)
	}
	if fr.Power != civ.S_PWR_OFF {
		t.Fatalf("FakeRig power = %d, want off", fr.Power)
	}
	if err := r.SendMorse("SO"); err != nil {
		t.Fatalf("SendMorse: %v", err)
	}
	if err := r.SendDTMF("1234"); !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("SendDTMF should be not-implemented, got %v", err)
	}
}

func TestSatelliteAndBandscope(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetSatMode(true); err != nil {
		t.Fatalf("SetSatMode: %v", err)
	}
	on, _ := r.GetSatMode()
	if !on {
		t.Fatal("sat mode = false, want true")
	}
	if err := r.SetSatMem(3); err != nil {
		t.Fatalf("SetSatMem: %v", err)
	}
	if _, err := r.ReadSatMem(3); !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("ReadSatMem should be not-implemented, got %v", err)
	}
	if err := r.SetBandScope(true); err != nil {
		t.Fatalf("SetBandScope: %v", err)
	}
	bs, _ := r.GetBandScope()
	if !bs {
		t.Fatal("bandscope = false, want true")
	}
	if err := r.SetSweepInterval(5); err != nil {
		t.Fatalf("SetSweepInterval: %v", err)
	}
	if err := r.SetSweepInterval(7); err == nil {
		t.Fatal("SetSweepInterval(7) should be invalid")
	}
}

func TestTransceiveReconciliation(t *testing.T) {
	r, _ := newTestRig(t)
	evtCh := make(chan Event, 1)
	sub := r.Bus().Subscribe(func(e Event) { evtCh <- e })
	defer sub.Unsubscribe()

	// Radio pushes a transceive frequency frame for 146.520 MHz.
	bcd, _ := civ.EncodeFreq(146520000)
	frame := civ.BuildFrame(0x60, civ.CTRLID, civ.C_SND_FREQ, civ.SNone, bcd)
	if err := r.Events().Push(frame); err != nil {
		t.Fatalf("Push: %v", err)
	}

	// The listener delivers asynchronously; wait for the bus event.
	var got Event
	select {
	case got = <-evtCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for transceive reconciliation event")
	}
	if got.Kind != EventStateChanged || got.Field != "freq" {
		t.Fatalf("event = %+v, want StateChanged/freq", got)
	}

	f, ok := func() (uint64, bool) {
		r.st.mu.RLock()
		defer r.st.mu.RUnlock()
		v, present := r.st.freq[VFOMain]
		return v, present
	}()
	if !ok || f != 146520000 {
		t.Fatalf("cache freq = %d (present=%v), want 146520000", f, ok)
	}
}

func TestResync(t *testing.T) {
	r, fr := newTestRig(t)
	fr.Freq = 435000000
	if err := r.Resync(); err != nil {
		t.Fatalf("Resync: %v", err)
	}
	f, _ := r.GetFreq(VFOMain)
	if f != 435000000 {
		t.Fatalf("after resync freq = %d, want 435000000", f)
	}
	snap := r.StateSnapshot()
	if snap["active_vfo"] != "MAIN" {
		t.Fatalf("snapshot active_vfo = %v, want MAIN", snap["active_vfo"])
	}
}

// TestRITRangeSSB pins D1 range enforcement: ±1 kHz on SSB (USB).
func TestRITRangeSSB(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetMode(VFOMain, civ.ModeUSB, 2); err != nil {
		t.Fatalf("SetMode USB: %v", err)
	}
	if err := r.SetRIT(1000); err != nil {
		t.Fatalf("SetRIT +1000 (at limit) should be allowed: %v", err)
	}
	if err := r.SetRIT(-1000); err != nil {
		t.Fatalf("SetRIT -1000 (at limit) should be allowed: %v", err)
	}
	if err := r.SetRIT(2000); err == nil {
		t.Fatal("SetRIT +2000 in USB should be rejected (max ±1 kHz)")
	}
	if err := r.SetXIT(1500); err == nil {
		t.Fatal("SetXIT +1500 in USB should be rejected (max ±1 kHz)")
	}
}

// TestRITRangeFM pins D1 range enforcement: ±5 kHz on FM.
func TestRITRangeFM(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetMode(VFOMain, civ.ModeFM, 2); err != nil {
		t.Fatalf("SetMode FM: %v", err)
	}
	if err := r.SetRIT(5000); err != nil {
		t.Fatalf("SetRIT +5000 (at limit) in FM should be allowed: %v", err)
	}
	if err := r.SetRIT(-5000); err != nil {
		t.Fatalf("SetRIT -5000 (at limit) in FM should be allowed: %v", err)
	}
	if err := r.SetRIT(6000); err == nil {
		t.Fatal("SetRIT +6000 in FM should be rejected (max ±5 kHz)")
	}
}

// TestRITRoundTrip verifies the offset is cached and readable after a set.
func TestRITRoundTrip(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetMode(VFOMain, civ.ModeUSB, 2); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if err := r.SetRIT(750); err != nil {
		t.Fatalf("SetRIT: %v", err)
	}
	if got := r.st.rit; got != 750 {
		t.Fatalf("cached rit = %d, want 750", got)
	}
	if err := r.SetXIT(-250); err != nil {
		t.Fatalf("SetXIT: %v", err)
	}
	if got := r.st.xit; got != -250 {
		t.Fatalf("cached xit = %d, want -250", got)
	}
}

// TestSatellitePair pins D2 uplink/downlink pairing: sets both VFOs and enables
// SATMODE, and the pair is readable back from state.
func TestSatellitePair(t *testing.T) {
	r, _ := newTestRig(t)
	pair := SatellitePair{
		DownlinkHz:   145_120_000, DownlinkMode: civ.ModeUSB,
		UplinkHz:     435_175_000, UplinkMode: civ.ModeFM,
	}
	if err := r.SetSatellitePair(pair); err != nil {
		t.Fatalf("SetSatellitePair: %v", err)
	}
	got, err := r.GetSatellitePair()
	if err != nil {
		t.Fatalf("GetSatellitePair: %v", err)
	}
	if got != pair {
		t.Fatalf("pair = %+v, want %+v", got, pair)
	}
	// Both VFOs should carry the paired frequencies in the authoritative cache
	// (per-VFO; FakeRig stores a single freq so we assert on the cache, not a re-read).
	r.st.mu.RLock()
	aFreq, bFreq := r.st.freq[VFOA], r.st.freq[VFOMB]
	aMode, bMode := r.st.mode[VFOA], r.st.mode[VFOMB]
	r.st.mu.RUnlock()
	if aFreq != pair.DownlinkHz || aMode != pair.DownlinkMode {
		t.Fatalf("VFO A = %d/%s, want downlink %d/%s", aFreq, aMode, pair.DownlinkHz, pair.DownlinkMode)
	}
	if bFreq != pair.UplinkHz || bMode != pair.UplinkMode {
		t.Fatalf("VFO B = %d/%s, want uplink %d/%s", bFreq, bMode, pair.UplinkHz, pair.UplinkMode)
	}
	// SATMODE should be enabled.
	if on, _ := r.GetSatMode(); !on {
		t.Fatal("satmode should be ON after SetSatellitePair")
	}
}

// TestSatellitePairValidation rejects an incomplete pair (missing a frequency).
func TestSatellitePairValidation(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetSatellitePair(SatellitePair{UplinkHz: 435_000_000}); err == nil {
		t.Fatal("SetSatellitePair without downlink should be rejected")
	}
	if err := r.SetSatellitePair(SatellitePair{DownlinkHz: 145_000_000}); err == nil {
		t.Fatal("SetSatellitePair without uplink should be rejected")
	}
}

// TestSweepInterval pins D3 bandscope sweep interval: valid 3/5/10 tracked, others rejected.
func TestSweepInterval(t *testing.T) {
	r, _ := newTestRig(t)
	for _, s := range []int{3, 5, 10} {
		if err := r.SetSweepInterval(s); err != nil {
			t.Fatalf("SetSweepInterval(%d): %v", s, err)
		}
		got, _ := r.GetSweepInterval()
		if got != s {
			t.Fatalf("GetSweepInterval = %d, want %d", got, s)
		}
	}
	for _, bad := range []int{0, 1, 2, 7, 60} {
		if err := r.SetSweepInterval(bad); err == nil {
			t.Fatalf("SetSweepInterval(%d) should be rejected", bad)
		}
	}
}

// TestMemoryManager pins D4/D10: write a channel, read it back, list the table,
// and clear with confirmation.
func TestMemoryManager(t *testing.T) {
	r, _ := newTestRig(t)

	// Write a memory entry.
	entry := MemEntry{Channel: 5, Freq: 145_230_000, Mode: civ.ModeUSB}
	if err := r.WriteMemEntry(5, entry); err != nil {
		t.Fatalf("WriteMemEntry: %v", err)
	}

	// Read it back.
	got, err := r.ReadMem(5)
	if err != nil {
		t.Fatalf("ReadMem: %v", err)
	}
	if got.Channel != 5 || got.Freq != entry.Freq {
		t.Fatalf("ReadMem = %+v, want channel 5 freq %d", got, entry.Freq)
	}

	// Table includes the entry.
	table := r.MemoryTable()
	found := false
	for _, e := range table {
		if e.Channel == 5 {
			found = true
		}
	}
	if !found {
		t.Fatalf("MemoryTable missing channel 5: %+v", table)
	}

	// Clear requires confirmation.
	if err := r.ClearMemChannel(5, false); err == nil {
		t.Fatal("ClearMemChannel without confirm should be rejected")
	}
	if err := r.ClearMemChannel(5, true); err != nil {
		t.Fatalf("ClearMemChannel with confirm: %v", err)
	}
	// After clear, the channel is blank in the table.
	for _, e := range r.MemoryTable() {
		if e.Channel == 5 && !e.Blank {
			t.Fatal("channel 5 should be blank after clear")
		}
	}
}

// TestMemoryRangeRejectsOutOfRange pins D4 channel bounds.
func TestMemoryRangeRejectsOutOfRange(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.WriteMemEntry(9999, MemEntry{Freq: 145000000}); err == nil {
		t.Fatal("WriteMemEntry out-of-range channel should be rejected")
	}
	if _, err := r.ReadMem(-1); err == nil {
		t.Fatal("ReadMem negative channel should be rejected")
	}
}

// TestVoxDelay pins the T16 extended-menu VOX delay control.
func TestVoxDelay(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetVoxDelay(10); err != nil {
		t.Fatalf("SetVoxDelay: %v", err)
	}
	got, _ := r.GetVoxDelay()
	if got != 10 {
		t.Fatalf("GetVoxDelay = %d, want 10", got)
	}
	for _, bad := range []int{-1, 256} {
		if err := r.SetVoxDelay(bad); err == nil {
			t.Fatalf("SetVoxDelay(%d) should be rejected", bad)
		}
	}
}

// TestModeMapQuirk pins the D5 firmware flag: toggling it changes how FM/RTTY
// encode, and RTTY stays a selectable mode.
func TestModeMapQuirk(t *testing.T) {
	r, _ := newTestRig(t)
	if on, _ := r.GetModeMapQuirk(); on {
		t.Fatal("quirk should default off")
	}
	// Normal map: FM -> 0x05.
	if b := civ.EncodeMode(civ.ModeFM, false); b != byte(civ.ModeFM) {
		t.Fatalf("normal EncodeMode(FM) = %#x", b)
	}
	// Quirk on: FM <-> RTTY swap.
	if err := r.SetModeMapQuirk(true); err != nil {
		t.Fatalf("SetModeMapQuirk: %v", err)
	}
	if on, _ := r.GetModeMapQuirk(); !on {
		t.Fatal("quirk should be on after Set")
	}
	if b := civ.EncodeMode(civ.ModeFM, true); b != byte(civ.ModeRTTY) {
		t.Fatalf("quirk EncodeMode(FM) = %#x, want RTTY %#x", b, byte(civ.ModeRTTY))
	}
	if m := civ.DecodeMode(byte(civ.ModeRTTY), true); m != civ.ModeFM {
		t.Fatalf("quirk DecodeMode(RTTY) = %s, want FM", m)
	}
	_ = r // keep rig reference for clarity
}

// TestDCSRoundTrip pins D6: a DTCS code set and read back.
func TestDCSRoundTrip(t *testing.T) {
	r, _ := newTestRig(t)
	if err := r.SetDCS(45); err != nil {
		t.Fatalf("SetDCS: %v", err)
	}
	got, err := r.GetDCS()
	if err != nil {
		t.Fatalf("GetDCS: %v", err)
	}
	if got != 45 {
		t.Fatalf("DCS = %d, want 45", got)
	}
	if err := r.SetDCS(999); err == nil {
		t.Fatal("SetDCS(999) out of range should be rejected")
	}
}

// TestOptimisticRollback pins D8: a rejected write rolls the cache back to the
// previous value instead of leaving the optimistic (rejected) value in place.
func TestOptimisticRollback(t *testing.T) {
	fr := transport.NewFakeRig()
	r, err := New(Config{Transport: fr})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()

	// Establish a known baseline.
	if err := r.SetFreq(VFOMain, 145000000); err != nil {
		t.Fatalf("baseline SetFreq: %v", err)
	}

	// Now make the rig NAK frequency writes.
	fr.NakCommands = map[byte]bool{civ.C_SET_FREQ: true}

	if err := r.SetFreq(VFOMain, 435000000); err == nil {
		t.Fatal("SetFreq should fail when the rig NAKs")
	}

	// The cache must have rolled back to the baseline, not the rejected value.
	if got := r.freqOf(VFOMain); got != 145000000 {
		t.Fatalf("cache after NAK = %d, want rolled-back 145000000", got)
	}
}

// TestGetFreqCacheFallback pins T17/D8: when the live readback fails (transient
// 19200-baud flake), GetFreq falls back to the authoritative cache instead of
// erroring, so the control surface stays usable.
func TestGetFreqCacheFallback(t *testing.T) {
	fr := transport.NewFakeRig()
	r, err := New(Config{Transport: fr})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()

	// Populate the authoritative cache with a known frequency.
	if err := r.SetFreq(VFOMain, 145000000); err != nil {
		t.Fatalf("SetFreq: %v", err)
	}

	// Now make the rig NAK frequency READS (simulate a transient readback failure).
	fr.NakCommands = map[byte]bool{civ.C_RD_FREQ: true}

	got, err := r.GetFreq(VFOMain)
	if err != nil {
		t.Fatalf("GetFreq should fall back to cache, got error: %v", err)
	}
	if got != 145000000 {
		t.Fatalf("GetFreq fallback = %d, want cached 145000000", got)
	}
}

// TestGetModeCacheFallback pins the same T17/D8 fallback for GetMode.
func TestGetModeCacheFallback(t *testing.T) {
	fr := transport.NewFakeRig()
	r, err := New(Config{Transport: fr})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()

	// Populate the cache with a known mode.
	if err := r.SetMode(VFOMain, civ.ModeUSB, 0); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	// NAK mode reads to simulate a transient readback failure.
	fr.NakCommands = map[byte]bool{civ.C_RD_MODE: true}

	m, _, err := r.GetMode(VFOMain)
	if err != nil {
		t.Fatalf("GetMode should fall back to cache, got error: %v", err)
	}
	if m != civ.ModeUSB {
		t.Fatalf("GetMode fallback = %s, want cached USB", m)
	}
}
