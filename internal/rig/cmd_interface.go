package rig

import "gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"

// Command is the shared dispatch surface for the IC-910. Both the HTTP/WS API
// (internal/api) and the rigctld wire protocol (internal/rigctld) depend on this
// interface — never on *Rig directly — so either surface can be tested against a
// stub and swapped without coupling to the state engine's internals.
//
// Semantics:
//   - Get* reads return the value AND refresh the authoritative cache; they may
//     fail with a NAK-derived error if the rig cannot report the value.
//   - Set* send the CI-V frame, update the cache on success, and publish an event
//     on the bus. They return an error (rigErr or ErrNotImplemented) on failure.
//   - PTT is gated by PTTPolicy: a blocked decision returns *ErrPTTBlocked without
//     touching the wire or the cache.
//   - Ops with no CI-V equivalent on the IC-910 (SendDTMF, Reset, ReadSatMem,
//     WriteSatMem) return ErrNotImplemented so surfaces map them to ENIMPL (-4).
type Command interface {
	// Frequency / mode / VFO.
	GetFreq(vfo VFO) (uint64, error)
	SetFreq(vfo VFO, hz uint64) error
	GetMode(vfo VFO) (civ.Mode, int, error)
	SetMode(vfo VFO, m civ.Mode, pb int) error
	GetVFO() (VFO, error)
	SetVFO(v VFO) error
	XCHG() error

	// PTT / DCD.
	SetPTT(on bool) error
	GetPTT() (bool, error)
	GetDCD() (bool, error)

	// Split / duplex.
	SetSplit(m SplitMode) error
	GetSplit() (SplitMode, error)
	SetSplitVFO(on bool, txvfo VFO) error
	GetSplitVFO() (bool, VFO, error)
	SetSplitFreq(hz uint64) error
	GetSplitFreq() (uint64, error)
	SetSplitMode(m civ.Mode, pb int) error
	GetSplitMode() (civ.Mode, int, error)
	SetTrn(on bool) error
	GetTrn() (bool, error)

	// Tuning step.
	SetTS(hz int) error
	GetTS() (int, error)

	// RIT / XIT (D1).
	SetRIT(hz int) error
	GetRIT() (int, error)
	SetXIT(hz int) error
	GetXIT() (int, error)

	// Antenna / attenuator.
	SetAnt(n int) error
	GetAnt() (int, error)
	SetAtt(dB int) error
	GetAtt() (int, error)

	// Functions / levels / meters.
	SetFunc(f Func, on bool) error
	GetFunc(f Func) (bool, error)
	SetLevel(l Level, v int) error
	GetLevel(l Level) (int, error)
	GetMeter(m Meter) (int, error)

	// CTCSS / DCS / repeater.
	SetCTCSS(tone float64) error
	GetCTCSS() (float64, error)
	SetCTCSSSQL(on bool) error
	SetDCS(code int) error
	GetDCS() (int, error)
	SetRptrShift(s Shift) error
	SetRptrOffs(hz int) error
	GetRptrOffs() (int, error)

	// Memory.
	SetMem(n int) error
	GetMem() (int, error)
	WriteMem() error
	Mem2VFO() error
	ClearMem() error
	ReadMem(n int) (MemEntry, error)
	WriteMemEntry(n int, e MemEntry) error
	MemoryTable() []MemEntry
	ClearMemChannel(n int, confirm bool) error

	// Scan / VFO ops / power.
	Scan(op ScanOp) error
	VFOOp(op VFOOp) error
	SetPower(p PowerState) error
	GetPower() (PowerState, error)

	// Morse / DTMF / reset.
	SendMorse(s string) error
	SendDTMF(d string) error
	Reset() error

	// Delta features (Phase 3).
	SetSatMode(on bool) error
	GetSatMode() (bool, error)
	SetSatMem(n int) error
	ReadSatMem(n int) (SatMem, error)
	WriteSatMem(n int, m SatMem) error
	SetSatellitePair(p SatellitePair) error
	GetSatellitePair() (SatellitePair, error)
	SetBandScope(on bool) error
	GetBandScope() (bool, error)
	SetSweepInterval(s int) error
	GetSweepInterval() (int, error)
	SetVoxDelay(ms int) error
	GetVoxDelay() (int, error)
	SetModeMapQuirk(on bool) error
	GetModeMapQuirk() (bool, error)
}

// Stateful extends Command with the state-engine operations that are not part of
// the per-command surface but that surfaces (API reconnect, resync) need.
type Stateful interface {
	Command
	Resync() error
	StateSnapshot() map[string]any
	Caps() Caps
	Bus() *Bus
}

// Compile-time assertions: *Rig satisfies both interfaces.
var (
	_ Command  = (*Rig)(nil)
	_ Stateful = (*Rig)(nil)
)
