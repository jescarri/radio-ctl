# radio-ctl — Go design contract (keystone interfaces)

Ground truth from Hamlib master (`rigs/icom/ic910.c`, `rigs/icom/icom_defs.h`,
`rigs/icom/frame.c`, `src/misc.c`). These byte values are authoritative; the plan's
`AA…AA` framing note was incorrect — real CI-V is below.

## CI-V frame (ICOM, half-duplex serial)

```
FE FE <addr> <ctrl> <cmd> [sub] [data…] FD
  PR  PR   re_id  CtrlID           FI
```
- `PR` = 0xFE (preamble, sent twice), `FI` = 0xFD (end-of-message).
- `re_id` = transceiver CI-V address. IC-910 default **0x60** (configurable).
- `CtrlID` = 0xE0 for half-duplex serial (Hamlib `CTRLID`). Use 0xE0.
- `sub` = optional single sub-command byte; omit when none (`S_NONE = -1`).
- Reply: rig sends **ACK = 0xFB** or **NAK = 0xFA**. ACK frame length = 6 bytes.
- Timeout 1000 ms, retry 3 (IC-910 caps).

## BCD frequency encoding (little-endian packed nibbles)

`to_bcd`: each byte holds two decimal digits — low nibble = units, high nibble = tens;
digits least-significant first. IC-910 sends **10 BCD digits = 5 bytes** (`freq_len=5`).
Example: 145 000 000 Hz → digits 1,4,5,0,0,0,0,0,0,0 packed little-endian → `00 00 00 45 01`. Decode with the inverse (from_bcd).

## IC-910 mode / passband map (rig2icom_mode + ic910_r2i_mode)

| Hamlib mode | CI-V mode byte |
|---|---|
| LSB | 0x00 |
| USB | 0x01 |
| CW  | 0x03 |
| RTTY| 0x04 (NOT in IC-910 caps; D5) |
| FM  | 0x05 |

Passband: IC-910 is a 2-width rig → normal = omit passband byte; narrow = 0x02
(`PD_NARROW_2`). **Firmware quirk (D5):** some units swap FM(0x05)/RTTY(0x04);
Hamlib `HAVE_WEIRD_IC910_MODES` maps FM→RTTY on set, RTTY→FM on get. Expose a
per-unit `ModeMapQuirk bool` flag; default off (normal map).

## Command constants (icom_defs.h) — the ones IC-910 uses

Set freq 0x05 · Read freq 0x03 · Set mode 0x06 · Read mode 0x04 · Set VFO 0x07
Set mem 0x08 · Write mem 0x09 · Mem→VFO 0x0A · Clear mem 0x0B · R/O duplex offs 0x0C/0x0D
Ctl scan 0x0E · Ctl split 0x0F · Set ts 0x10 · Ctl att 0x11 · Ctl ant 0x12 · Ctl lvl 0x14
Rd SQS/meters 0x15 · Ctl func 0x16 · Send CW 0x17 · Set pwr 0x18 · Rd trx id 0x19
Ctl mem (IC-910H) 0x1A · Set tone 0x1B · Ctl PTT 0x1C · Ctl RIT/XIT 0x21

Key sub-commands:
- Set mode: LSB 0x00 USB 0x01 CW 0x03 RTTY 0x04 FM 0x05; passband narrow 0x02.
- Set VFO: A 0x00 B 0x01 MAIN 0xD0 SUB 0xD1 XCHG 0xB0 (BTOA 0xA0).
- Scan: stop 0x00 start(mem) 0x01 prog 0x02 resume-off 0xD0 resume-on 0xD3.
- Split: off 0x00 on 0x01 simplex 0x10 dup- 0x11 dup+ 0x12.
- Att: off 0x00 6dB 0x06 10dB 0x10 20dB 0x20 (IC-910 preamp/att = 20 dB).
- Ant: ant1 0x00 ant2 0x01.
- Level (Ctl lvl 0x14 subs): AF 0x01 RF 0x02 SQL 0x03 IF 0x04 APF 0x05 NR 0x06
  CWPITCH 0x09 RFPOWER 0x0A MICGAIN 0x0B KEYSPD 0x0C NOTCHF 0x0D COMP 0x0E
  VOXGAIN 0x16 ANTIVOX 0x17 CONTRAST 0x18 BRIGHT 0x19.
- Meters (Rd SQS 0x15 subs): SQL 0x01 SML 0x02 RFML 0x11 SWR 0x12 ALC 0x13 COMP 0x14.
- Func (Ctl func 0x16 subs): PAMP 0x02 AGC 0x12 NB 0x22 APF 0x32 NR 0x40 ANF 0x41
  TONE 0x42 TSQL 0x43 COMP 0x44 VOX 0x46 BKIN 0x47 AFC 0x4A DIAL_LK 0x50 SATM 0x5A.
- Power (Set pwr 0x18 subs): off 0x00 on 0x01 standby 0x02.
- PTT (Ctl PTT 0x1C subs): PTT 0x00 (data 0=off/1=on).
- RIT/XIT (Ctl RIT 0x21 subs): freq 0x00, RIT 0x01, XIT 0x02.
- Tone (Set tone 0x1B subs): rptr 0x00, sql 0x01, DTCS 0x02.
- **IC-910H Ctl mem (0x1A) subs:** RDWR_MEM 0x00 · SATMEM 0x01 · VOXGAIN 0x02 ·
  VOXDELAY 0x03 · ANTIVOX 0x04 · RIT 0x06 · SATMODE910 0x07 · BANDSCOPE 0x08.

## Go package layout & shared interfaces

Module: `gitlab.identitylabs.mx/ai/radio-ctl`. All code + comments in English.

### internal/civ (pure, no I/O)
```go
type Frame struct { Addr, Ctrl, Cmd byte; Sub *byte; Data []byte }
func BuildFrame(addr, ctrl, cmd byte, sub int /*-1 none*/, data []byte) []byte // FE FE addr ctrl cmd [sub] data FD
func ToBCD(freqHz uint64, digits int) []byte   // little-endian packed nibbles
func FromBCD(b []byte) uint64
type Mode byte; const (ModeLSB Mode=0x00; ModeUSB=0x01; ModeCW=0x03; ModeRTTY=0x04; ModeFM=0x05)
func EncodeFreq(freqHz uint64) ([]byte, error) // 5 bytes for IC-910
```
Plus constants for all Cn/S_ values above. Table-driven tests: BCD round-trips,
frame build byte-exact, mode map both directions (incl. quirk flag).

### internal/transport
```go
type Transport interface {
    // Send a raw CI-V frame and return the ACK/NAK + any data bytes read back.
    Transceive(frame []byte, wantData bool) (ack bool, resp []byte, err error)
    Close() error
}
// Serial implements Transport over /dev/ttyUSB* (8N1, configurable baud).
type Serial struct { Path string; Baud int; Addr byte }
// FakeRig implements Transport and emulates IC-910 responses for CI-free tests.
type FakeRig struct{ /* state: freq, mode, vfo, ptt, dcd, meters… */ }
```
Single-writer FIFO queue + transceive listener goroutine that parses radio-pushed
(transceive) events and invokes a callback. Tests against FakeRig only (no live port).

### internal/rig — authoritative state engine + shared Command interface
This is the single dispatch surface both `internal/api` and `internal/rigctld` use.
```go
type VFO int; const (VFOA, VFOMB, VFOMain, VFOSub, VFOMem VFO)
type Rig struct { /* caps, transport, state cache, writer queue, event bus */ }
// Command is the shared op interface. Every method returns (T, error).
type Command interface {
    GetFreq(vfo VFO) (uint64, error);  SetFreq(vfo VFO, hz uint64) error
    GetMode(vfo VFO) (civ.Mode, pbwidth int, error); SetMode(vfo VFO, m civ.Mode, pb int) error
    GetVFO() (VFO, error); SetVFO(v VFO) error; XCHG() error
    SetPTT(on bool) error; GetPTT() (bool, error); GetDCD() (bool, error) // PTT gated by caller policy
    SetSplit(mode SplitMode) error; GetSplit() (SplitMode, error)
    SetRIT(hz int) error; GetRIT() (int, error); SetXIT(hz int) error; GetXIT() (int, error)
    SetAnt(n int) error; GetAnt() (int, error)
    SetAtt(dB int) error; GetAtt() (int, error)
    SetFunc(f Func, on bool) error; GetFunc(f Func) (bool, error)
    SetLevel(l Level, v int) error; GetLevel(l Level) (int, error)
    GetMeter(m Meter) (int, error) // S/SWR/ALC/COMP
    SetCTCSS(tone float64) error; GetCTCSS() (float64, error); SetCTCSSSQL(on bool) error
    SetDCS(code int) error; GetDCS() (int, error)
    SetRptrShift(s Shift) error; SetRptrOffs(hz int) error; GetRptrOffs() (int, error)
    SetMem(n int) error; GetMem() (int, error); WriteMem() error; Mem2VFO() error; ClearMem() error
    Scan(op ScanOp) error; VFOOp(op VFOOp) error
    SetPower(pwr PowerState) error; GetPower() (PowerState, error)
    SendMorse(s string) error; SendDTMF(d string) error
    Reset() error
    // Delta (Phase 3)
    SatMode(on bool) error; GetSatMode() (bool, error); SetSatMem(n int) error; ReadSatMem(n int)(SatMem,error); WriteSatMem(n int,m SatMem)error
    BandScope(on bool) error; GetBandScope() (bool, error); SetSweepInterval(s int) error
}
```
State engine: authoritative cache of freq/mode/vfo/ptt/dcd/levels/funcs; event
invalidation on set; transceive-event reconciliation (radio pushed changes update
cache + broadcast); full re-read resync on reconnect. WS/event bus hook for
`internal/api`. PTT methods must consult a `PTTPolicy` gate so callers can forbid
live PTT (maintainer constraint).

## Testing rules
- Fake-rig only; NEVER open /dev/ttyUSB0 in tests or without explicit approval.
- PTT: unit/integration tests may drive FakeRig PTT; live PTT is gated on approval.
- `go build ./...` and `go test ./...` must pass (GOROOT=/usr/lib/go-1.24).
