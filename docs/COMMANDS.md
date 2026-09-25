# IC-910 Command Contract

`rig.Command` is the single dispatch surface both `internal/api` (HTTP/WS) and
`internal/rigctld` (TCP 4532 wire protocol) call. Surfaces depend on this
interface, never on `*rig.Rig`. This table is the authoritative mapping from a
Command method to the CI-V frame it emits, derived from Hamlib master
(`rigs/icom/ic910.c`, `rigs/icom/icom_defs.h`) and verified against the FakeRig.

Frame layout: `FE FE <addr=0x60> <ctrl=0xE0> <cmd> [sub] <data…> FD`. ACK=`FB`, NAK=`FA`.
BCD = little-endian packed nibbles unless noted. "5 BCD" = 5 bytes (10 digits).

| Command method | CI-V cmd / sub | data | readback | notes |
|---|---|---|---|---|
| SetFreq(vfo, hz) | `C_SET_FREQ` 0x05 | 5 BCD (hz) | — | per active VFO |
| GetFreq(vfo) | `C_RD_FREQ` 0x03 | — | 5 BCD → Hz | |
| SetMode(vfo, m, pb) | `C_SET_MODE` 0x06, sub=mode byte | passband byte if narrow (0x02), else none | — | mode via EncodeMode(+quirk) |
| GetMode(vfo) | `C_RD_MODE` 0x04 | — | [mode][passband?] | DecodeMode(+quirk) |
| SetVFO(v) | `C_SET_VFO` 0x07, sub=A/B/MAIN/SUB | — | — | MEM via SetMem |
| XCHG() | `C_SET_VFO` 0x07, sub=`S_VFO_XCHG` 0xB0 | — | — | MAIN↔SUB |
| SetPTT(on) | `C_CTL_PTT` 0x1C, sub=0x00 | [on?1:0] | — | **gated by PTTPolicy** |
| GetPTT() | (tracked) | — | — | authoritative cache |
| GetDCD() | `C_RD_SQSM` 0x15, sub=`S_METER_SQL` 0x01 | — | [open/close] | squelch condition |
| SetSplit(m) | `C_CTL_SPL` 0x0F, sub=S_SPL_* | — | — | off/on/simplex/dup± |
| GetSplit() | (tracked) | — | — | |
| SetRIT(hz) | `C_CTL_RIT` 0x21, sub=`S_RIT_RIT` 0x01 | 5 BCD (abs hz) | — | D1 |
| GetRIT() | `C_CTL_RIT` 0x21, sub=`S_RIT_FREQ` 0x00 | — | 5 BCD → Hz | |
| SetXIT(hz) | `C_CTL_RIT` 0x21, sub=`S_RIT_XIT` 0x02 | 5 BCD (abs hz) | — | D1 |
| GetXIT() | `C_CTL_RIT` 0x21, sub=`S_RIT_FREQ` 0x00 | — | 5 BCD → Hz | |
| SetAnt(n) | `C_CTL_ANT` 0x12, sub=S_ANT_1/2 | — | — | |
| GetAnt() | `C_CTL_ANT` 0x12 (read) | — | [ant] | |
| SetAtt(dB) | `C_CTL_ATT` 0x11, sub=S_ATT_* | — | — | 0/6/10/20 dB |
| GetAtt() | `C_CTL_ATT` 0x11 (read) | — | [dB] | |
| SetFunc(f,on) | `C_CTL_FUNC` 0x16, sub=S_FUNC_* | [on?1:0] | — | |
| GetFunc(f) | `C_CTL_FUNC` 0x16 (read) | — | [on] | |
| SetLevel(l,v) | `C_CTL_LVL` 0x14, sub=S_LV_* | [v 0-255] | — | |
| GetLevel(l) | `C_CTL_LVL` 0x14 (read) | — | [v] | |
| GetMeter(m) | `C_RD_SQSM` 0x15, sub=S_METER_* | — | [val] | S/SWR/ALC/COMP (D9) |
| SetCTCSS(hz) | `C_SET_TONE` 0x1B, sub=RPTR+SQL | **3 BCD BE** (hz×10) | — | Hamlib to_bcd_be |
| GetCTCSS() | `C_SET_TONE` 0x1B (read RPTR) | — | 3 BCD BE → hz | |
| SetCTCSSSQL(on) | `C_CTL_FUNC` 0x16, sub=`S_FUNC_TSQL` 0x43 | [on?1:0] | — | |
| SetDCS(code) | `C_SET_TONE` 0x1B, sub=`S_TONE_DTCS` 0x02 | [code] | — | D6 (probe per unit) |
| GetDCS() | `C_SET_TONE` 0x1B (read DTCS) | — | [code] | |
| SetRptrShift(s) | `C_CTL_SPL` 0x0F, sub=S_SPL_DUP_*/SIMPLEX | — | — | |
| SetRptrOffs(hz) | `C_CTL_DUP_OFFS` 0x0D | 5 BCD (abs hz) | — | |
| GetRptrOffs() | `C_R_O_DUP_OFFS` 0x0C | — | 5 BCD → Hz | |
| SetMem(n) | `C_SET_MEM` 0x08 | [n] | — | 1-99/100-105/106 |
| GetMem() | (tracked) | — | — | |
| WriteMem() | `C_WR_MEM` 0x09 | — | — | fire-and-forget |
| Mem2VFO() | `C_MEM2VFO` 0x0A | — | — | |
| ClearMem() | `C_CLR_MEM` 0x0B | — | — | D10 (UI confirms) |
| Scan(op) | `C_CTL_SCAN` 0x0E, sub=S_SCAN_* | — | — | mem scan only |
| VFOOp(op) | `C_SET_VFO` 0x07, sub=… | — | — | select/exchange |
| SetPower(p) | `C_SET_PWR` 0x18, sub=S_PWR_* | — | — | off/on/standby |
| GetPower() | (tracked) | — | — | |
| SendMorse(s) | `C_SEND_CW` 0x17 | s | — | fire-and-forget |
| SendDTMF(d) | — | — | — | **ErrNotImplemented** → ENIMPL(-4) |
| Reset() | — | — | — | **ErrNotImplemented** → ENIMPL(-4) |
| SetSatMode(on) | `C_CTL_MEM` 0x1A, sub=`S_MEM_SATMODE910` 0x07 | [on?1:0] | — | D2 (IC-910H) |
| GetSatMode() | (tracked) | — | — | no CAT read-back |
| SetSatMem(n) | `C_CTL_MEM` 0x1A, sub=`S_MEM_SATMEM` 0x01 | [n] | — | D2, 1-10 |
| ReadSatMem(n) | — | — | — | **ErrNotImplemented** (Phase 3 mem mgr) |
| WriteSatMem(n,m) | — | — | — | **ErrNotImplemented** (Phase 3 mem mgr) |
| SetBandScope(on) | `C_CTL_MEM` 0x1A, sub=`S_MEM_BANDSCOPE` 0x08 | [on?1:0] | — | D3 |
| GetBandScope() | (tracked) | — | — | |
| SetSweepInterval(s) | (tracked; applied on next bandscope enable) | — | — | D3, 3/5/10 s |

## Stateful extensions (not per-command)

- `Resync()` — full re-read of freq/mode/vfo/dcd/meters into the cache (WS
  reconnect, power-up, desync recovery). D8.
- `StateSnapshot()` — point-in-time copy of the authoritative cache for API/WS.
- `Caps()` — IC-910 capability set (modes, channels, tuning steps, filters,
  serial rates, timeout/retry, ModeMapQuirk flag).
- `Bus()` — event bus: StateChanged / PTT / DCD / Meter events for WS push.

## Error mapping to Hamlib codes (for the rigctld surface)

| Go error | Hamlib code | wire |
|---|---|---|
| nil (success) | RIG_OK 0 | `RPRT 0` |
| NAK from radio / short readback | EPROTO(8) or EINVAL(1) | `RPRT -8` / `RPRT -1` |
| ErrNotImplemented | ENIMPL(4) | `RPRT -4` |
| *ErrPTTBlocked (policy) | ERJCTED(9) | `RPRT -9` |
| range/invalid arg | EINVAL(1) | `RPRT -1` |
