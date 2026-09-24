# IC-910 CAT Control — Go API + Web UI Plan

Goal: a Go API that controls an ICOM IC-910(H) via CAT with full feature parity to
`rigctl`, plus the features `rigctl`/Hamlib cannot reach, exposed through a Web UI
that is a feature-perfect replacement for the radio's aging LCD.

## Connection path (confirmed)

- USB → FTDI chip (USB-serial adapter) into the IC-910 CAT port (RS-232, 8N1).
- Serial rates supported by the rig: 300–19200 baud (Hamlib caps; 4800 is the
  ICOM-recommended default for CI-V).
- CI-V address: default `0x60` (96 decimal), configurable.
- The Go server runs on the machine holding the FTDI adapter; the Web UI reaches
  it over HTTP + WebSocket.

## 1. Verified facts (sources)

### 1.1 Hamlib / rigctl capabilities for IC-910
Source: `rigs/icom/ic910.c`, `rigs/icom/icom_defs.h` (Hamlib master),
https://hamlib.sourceforge.net/html/rigctl.1.html

- Transport: CI-V binary frames `AA 00 <cmd> [sub] [data...] AA`; ACK `0xFB`,
  NAK `0xFA`; Hamlib uses timeout 1000 ms, 3 retries.
- Modes declared: SSB, CW, FM (RTTY byte exists in protocol but is NOT declared;
  some firmware units swap the FM/RTTY code — Hamlib ships a
  `HAVE_WEIRD_IC910_MODES` workaround).
- VFOs: MAIN/SUB × A/B + MEM. Scan: memory scan only.
- VFO ops: FROM_VFO, TO_VFO, CPY, MCL, XCHG.
- Funcs (get/set): NB, NR, ANF, TONE, TSQL, COMP, VOX, FBKIN, AFC, SATMODE, SCOPE.
- Levels (get/set): AF, RF, SQL, IF, NR, CWPITCH, RFPOWER, MICGAIN, KEYSPD,
  COMP, VOXGAIN, VOXDELAY, ANTIVOX, ATT, PREAMP + S-meter read.
- Channels: 1–99 MEM, 100–105 EDGE, 106 CALL. No banks, no channel names.
- Bands: 144–148/146 MHz, 430–450/440 MHz, 1240–1300 MHz (USA/EU range lists).
- Filters: SSB/CW 2.3 kHz built-in; CW 600 Hz with optional FL-132/FL-133;
  FM 15 kHz / 6 kHz.
- IC-910H-specific subcommands under `C_CTL_MEM (0x1A)`:
  - `00h` Read/write memory channel (`S_MEM_RDWR_MEM`)
  - `01h` Satellite memory (`S_MEM_SATMEM`) — 10 satellite memories
  - `04h` Anti-VOX (`S_MEM_ANTIVOX`)
  - `06h` RIT select (0=OFF, 1=ON, 2=sub-dial) (`S_MEM_RIT`)
  - `07h` Satellite mode on/off (`S_MEM_SATMODE910`)
  - `08h` Simple bandscope on/off (`S_MEM_BANDSCOPE`)
- Transceive: the rig pushes frequency/mode/PTT events; Hamlib exposes this via
  `decode_event`.

### 1.2 rigctl command surface (man page)
Commands a replacement must speak:
`set_freq/get_freq`, `set_mode/get_mode`, `set_vfo/get_vfo`, `set_rit/get_rit`,
`set_xit/get_xit`, `set_ptt/get_ptt`, `get_dcd`, `set_split_{vfo,freq,mode}`,
`set_ant/get_ant`, `send_morse`, `set_rptr_shift/offs`, `set_ctcss_tone/sql`,
`set_dcs_code/sql`, `set_ts/get_ts`, `set_func/get_func`, `set_level/get_level`,
`set_parm/get_parm`, `set_bank/set_mem/get_mem`, `vfo_op`, `scan`,
`set_channel/get_channel`, `set_trn/get_trn`, `reset`,
`set_powerstat/get_powerstat`, `send_dtmf/recv_dtmf`, `get_info`, `dump_caps`,
`power2mW/mW2power`, `send_cmd/send_cmd_rx`.

### 1.3 IC-910H manual — CAT control command table
Source: IC-910H instruction manual, Chapter 13 "CONTROL COMMAND" (pp. 79–86),
https://www.radioamatore.info/attachments/1441_IC-910H_user_manual.pdf

Verified rows (exact descriptions from the manual):
- "Send frequency data for transceive." / "Send mode data for transceive."
- "Read operating frequency data." / "Read operating mode data."
- "Set operating frequency." + mode set rows (LSB/USB/CW/FM)
- VFO select, VFO A/B, equalize, switch; MAIN/SUB VFO select
- "Select memory mode.", "Select memory channel.", "Memory write.",
  "Transfer memory contents to VFO.", "Memory clear."
- Duplex offset read/set; scan cancel/start; "Set scan resume OFF/ON."
- Split ON/OFF, simplex, DUP−, DUP+
- Tuning steps: 1/10/50/100 Hz; 1/5/6.25/10/12.5/20/25/100 kHz
- "Turn attenuator OFF/ON."
- "Set satellite memory."
- "Read the transceiver ID."
- "Set RIT (0=OFF; 1=ON; 2=Sub dial)."
- "Set satellite mode (0=OFF; 1=ON...)"

### 1.4 Waterfall / spectrum — HARD LIMITATION (important)
Facts, verified against the manual:

1. The word **"waterfall" does not appear anywhere** in the IC-910H instruction
   manual (full-text check of all 86 pages).
2. The only spectrum feature is the **"Simple band scope"** (manual p. 31):
   > "This function allows you to visually 'sweep' an area surrounding the set
   > frequency for other signals. Detected signals are indicated graphically on
   > the S-meter."
   - Enabled with `[SWP]`; "Detected signals are indicated using the S-meter".
   - Detection is binary: "The signal availability is detected by the noise
     squelch condition (open or close)."
   - Sweep interval selectable 3/5/10 s (manual p. 69, SWP set mode).
   This is a slow dot-sweep on the LCD S-meter bar — not an FFT display, no
   persistence, no time axis.
3. **No CAT command reads spectrum data.** The Chapter 13 control-command table
   contains no amplitude-vs-frequency sample readout. Hamlib agrees: it exposes
   only bandscope ON/OFF (`S_MEM_BANDSCOPE` under `0x1A`). ICOM's
   `C_CTL_SCP (0x27)` "Scope control & data" command exists in the protocol for
   much newer rigs (IC-7800/9700 class) and is NOT part of the IC-910 table.

**Consequence:** a real waterfall display in the Web UI is impossible via CAT on
this radio. The honest deliverables are:
- Bandscope ON/OFF + sweep-interval control (real rig features).
- Optional: a clearly-labeled "simulated scope" that sweeps squelch/S-meter
  state to mimic the LCD behavior — cosmetic, not spectrum data.
- If a true waterfall is a hard requirement, it needs an external SDR receiver
  (e.g., RTL-SDR) alongside the rig — separate subsystem, out of CAT scope.

## 2. Delta vs rigctl/Hamlib (what this project adds or fixes)

| # | Item | Status in Hamlib | This project |
|---|------|------------------|--------------|
| D1 | RIT/XIT offset | `max_rit = Hz(0)` — broken/no-op | Implement `C_CTL_RIT (0x21h)` + `S_MEM_RIT` select; ±1 kHz SSB/CW, ±5 kHz FM |
| D2 | Satellite memory (10) | Command exists in protocol, no rigctl surface | First-class `/satellite` API: mode on/off, sat-mem select, read/write contents |
| D3 | Bandscope data | ON/OFF only; no data (radio limitation) | ON/OFF + sweep interval control; simulated-sweep panel; NO real waterfall (see 1.4) |
| D4 | Channel names / memo pads | `chan_desc_sz = 0` | Structured channel records in our own DB (freq/mode/filter/tones per band), JSON import/export |
| D5 | RTTY mode | Not declared in caps | Expose RTTY/CW-R/RTTY-R with per-unit firmware mode-map flag |
| D6 | DCS codes | `dcs_list = NULL` | Implement via `C_SET_TONE 02h` where the unit supports it; probe at commissioning |
| D7 | Power meter (watts) | Not exposed | Read via `C_RD_SQSM` if the unit answers; otherwise RFPOWER set-value only |
| D8 | VFO sync tracking | rigctl can desync on button presses | Authoritative state engine + transceive event reconciliation + full re-read on reconnect |
| D9 | Meters (S/SWR/ALC/COMP) | Squelch/S only in practice | Poll `C_RD_SQSM (0x15h)` subs 02h/12h/13h/14h into live meters |
| D10 | Memory clear (`C_CLR_MEM 0x0Bh`) | Not wired for IC-910 in caps vfo_ops | Expose with explicit confirmation in UI |

## 3. Architecture

```
Browser Web UI (SPA: panels per LCD function)
   │  REST (commands/state) + WebSocket (live state, meters, events)
Go API server (stdlib net/http or chi; gorilla/websocket)
   │
Rig State Engine — authoritative cache, command queue (single writer),
   transceive event reconciliation, conflict detection, reconnect resync
   │
CI-V Protocol Layer — frame codec (AA 00 … AA), BCD frequency encoding,
   mode/level byte maps, ACK/NAK + timeout(1s)/retry(3)
   │
Serial Transport — FTDI USB-serial (/dev/ttyUSB*), 8N1, 4800 baud default,
   CI-V address 0x60 default; one writer goroutine, FIFO of frames
```

Repository layout:
```
radio-ctrl/
├── cmd/rigctrld/        # API server binary
├── cmd/rigctl-golang/   # rigctl-compatible CLI (conformance harness)
├── internal/civ/        # frame codec, BCD, command constants (pure Go, tested)
├── internal/rig/        # IC-910 rig model: caps, state engine, op mapping
├── internal/transport/  # serial (FTDI) + fake-rig test transport
├── internal/api/        # HTTP handlers, WebSocket hub
├── web/                 # SPA (React or Svelte)
└── docs/                # this plan, protocol notes, conformance results
```

## 4. Phased implementation plan

### Phase 0 — Protocol foundation
1. CI-V frame codec: BCD frequency encode/decode (`145.0000 MHz → 1 4 5 0 0 0 0 0`),
   mode+passband bytes, level bytes; ACK/NAK handling; 1 s timeout, 3 retries.
2. Serial transport (FTDI): raw PTY config 8N1 4800; single-writer command queue;
   transceive listener goroutine parsing radio-pushed events.
3. State engine skeleton: authoritative cache + event invalidation + WS broadcast.
4. Fake-rig stub (emulates IC-910 responses) for CI-free integration tests.
- **Milestone:** `f/F/m/M` round-trips verified against the real rig over FTDI;
  firmware mode-map probe (FM/RTTY quirk check) recorded in docs.

### Phase 1 — rigctl command parity
5. HTTP API for the full command table (§1.2), each mapped to CI-V:
   freq/mode/vfo, PTT/DCD, split/duplex, levels, funcs, CTCSS/repeater,
   memory select/write/read (`0x1A 00h`)/clear, scan start/stop/resume,
   VFO ops, tuning step, attenuator, antenna, power on/off/standby, DTMF, Morse.
6. `rigctl-golang` CLI speaking the rigctl grammar — doubles as conformance test.
- **Milestone:** fixed command script run against real `rigctl -m <ic910>` and
  `rigctl-golang` produces identical rig states; diff recorded in docs.

### Phase 2 — Delta features (D1–D10)
7. RIT/XIT full implementation (D1).
8. Satellite suite: SATMODE on/off, sat-memory select + read/write (10 memories),
   uplink/downlink pairing, SWP per-link tuning enable/disable (D2).
9. Bandscope panel: ON/OFF + sweep interval (3/5/10 s); optional simulated-sweep
   visualization; explicit "no real waterfall on this rig" note in UI (D3).
10. Live meters: S/SWR/ALC/COMP polling into WS stream (D7, D9).
11. Memory manager: per-band channel tables (99 + 6 edges + call), blank-channel
    handling, JSON import/export of our own structured records (D4, D10).
12. Extended menu parity: AGC speed, APF, NOTCH, dial lock, VOX gain/delay/
    anti-VOX, backlight/sleep/contrast/brightness via `C_CTL_MEM` parameter
    subcommands; RTTY exposure with firmware flag (D5); DCS probe + support (D6).
13. State-engine hardening: optimistic UI, conflict detection on radio-button
    changes mid-session, full re-read resync on WS reconnect (D8).

### Phase 3 — Web UI (parallelizable from Phase 2)
14. SPA panels: MAIN VFO, SUB VFO, Split/Duplex, Memory, Satellite, Functions/
    Menu, Meters + Scope, Settings. Big-button keyboard-friendly layout for
    field use; dark theme matching the LCD aesthetic.
15. Offline tolerance: service worker caches last-known state; STALE banner on
    WS drop; reconnect resync (ties to 13).

## 5. Testing strategy
- **Unit:** frame codec BCD round-trips, ACK/NAK, mode/level byte maps — table-driven, pure Go.
- **Integration:** fake-rig stub emulating IC-910 responses; full API exercised without hardware.
- **Conformance:** `rigctl-golang` vs real `rigctl -m <ic910>` on a fixed script against the same rig; record diffs.
- **Hardware commissioning checklist:** firmware mode-map probe, DCS support probe,
  power-meter response probe, RIT range verification (±1 kHz / ±5 kHz).

## 6. Risks & open questions
1. **Firmware quirk:** FM/RTTY byte swap on some IC-910 units (Hamlib workaround) —
   must probe the specific unit in Phase 0 and store the mode map per-unit.
2. **Manual vs Hamlib command numbering:** the manual's Chapter 13 table numbers
   differ from Hamlib's `icom_defs.h` in places; trust Hamlib byte values
   (battle-tested) and verify each command empirically against the unit, logging
   raw frames to docs as evidence.
3. **Waterfall expectation:** not achievable via CAT on this radio (§1.4). Decision
   needed: accept bandscope-level scope UI, or add an external SDR subsystem later.
4. **Installed options:** confirm FL-132/FL-133 CW filter and 1200 MHz band unit
   presence so caps/UI match the physical hardware.
