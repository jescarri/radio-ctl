# IC-910 CAT Control — Go API + rigctld + Web UI Plan

> **2026-09-29 corrections (parity audit against Hamlib source and the live radio).**
> Some statements below were wrong and are superseded by docs/COMMANDS.md and
> docs/COMMISSIONING.md: successful get-commands are *not* followed by `RPRT 0`
> (§1.5); Hamlib 4.x also uses `RPRT` (no `OK`/`ERR` legacy format exists, so
> `--legacy-responses` was removed); on this IC-910 the RIT offset (`0x21`), meters
> other than S/squelch, DCS and antenna select are not available over CAT (D1, D6, D7,
> D9 are therefore limited to what the radio supports).


Goal: a Go server that controls an ICOM IC-910(H) via CAT with full feature parity
to `rigctl`, plus the features `rigctl`/Hamlib cannot reach, exposed through three
surfaces:
1. **Web/WebSocket API** — a Web UI that is a feature-perfect replacement for the
   radio's aging LCD (WS gives async push events rigctld cannot).
2. **rigctld wire protocol** (TCP 4532) — full support so standard clients
   (fldigi, qsstool, flrig, gqrx, `rigctl -m netrigctl`) work unchanged against us.
3. **rigctl CLI grammar** — local conformance harness (`rigctl-golang`).

**Unbreakable rule:** the rigctld surface must have full feature parity with the
upstream rigctld protocol (Hamlib master) — every command, response shape, error
code, handshake behavior, and daemon op. Parity deviations require an explicit,
documented exception approved by the maintainer; none are planned.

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

### 1.5 rigctld wire protocol (verified from Hamlib master source)
Sources: `tests/rigctld.c` (daemon), `tests/rigctl_parse.c` (~7,400-line shared
command parser/dispatcher), `rigs/dummy/netrigctl.c` (reference client),
`include/hamlib/rig.h` (error codes, `NETRIGCTL_RET "RPRT "`),
`doc/man1/rigctld.1` PROTOCOL section.

- **Transport:** plain TCP, default port **4532** (`-t/--port`, `-T/--listen-addr`),
dual-stack, no TLS, no Unix sockets, listen backlog 4. One detached thread per
connection, max 128 clients; all commands serialized daemon-wide by one global
mutex — a slow rig blocks every client (matches our single-writer design).
- **Framing:** line-based ASCII, LF-terminated output (CRLF input tolerated). Every
recognized command gets exactly one terminating `RPRT <code>` line: success
`RPRT 0`, failure `RPRT -<n>` with Hamlib error code. Get-commands emit value
line(s) before the `RPRT` line; set-commands emit only `RPRT 0`. There are no
one-way commands — even `set_ptt` is acked.
- **⚠ Legacy difference:** modern master uses `RPRT` only; Hamlib 4.x used
  `OK`/`ERR <code>`. **Decided:** default to modern `RPRT`; a `--legacy-responses`
  server flag switches output to the 4.x format for old clients (see Phase 2, item 7).
- **Silent no-response cases (deadlock traps for naive clients):** unknown command
  → logged to stderr, no reply; `#` comment lines consumed silently; `?` dumps help
  with no RPRT. Decision needed: match upstream silence or answer errors (see §6).
- **Extended Response Protocol (ERP):** prefixing a command with any punctuation
  char enables ERP for that one command only (`+` keeps newline records; `;`/`|`
  join into a single line). Shape: `<long_name>[: <vfo>] [args]<sep>` →
  `Key: value<sep>` data records → `RPRT 0`. State auto-resets after each command.
- **Handshake (client-side, must be answered correctly):** 1) `\chk_vfo` → bare
  `0`/`1`, exempt from RPRT/ERP/password; 2) `\dump_state` → protocol version 1,
then fixed-position lines (freq ranges, steps, filters, max_rit/xit, capability
bitmasks, then a `key=value` block incl. `vfo_ops=`, `ptt_type=`, `has_set_*`/`has_get_*`,
`timeout=`, `rigctld_version=`, optional `ctcss_list=`/`dcs_list=`, `level_gran=`/
`parm_gran=`, ending with `done`). This format is positionally fixed — must be
emitted exactly.
- **Command surface:** full rigctl grammar (upper=set, lower=get; long names as
  `\name`; VFO-mode daemons insert a VFO token after the command) plus daemon-only
  additions: `\chk_vfo`, `\set_vfo_opt`, `\get_vfo_info`, `\get_rig_info`,
  `\get_vfo_list`, `\get_modes`, `\get_mode_bandwidths`, `\halt` (kills daemon),
  `\pause <secs>`, `\password <md5>` (when built with `-A`), `\set_twiddle`/
  `\get_twiddle`, `\uplink`, `\set_cache`/`\get_cache`, `\set_clock`/`\get_clock`,
  `\set_separator`/`\get_separator`, `\set_lock_mode`/`\get_lock_mode`,
  `\client_version`, `\hamlib_version`, `\set_gpio`/`\get_gpio`, `\set_conf`/
  `\get_conf`, `\test`. New in master: streaming commands (`0xb0`–`0xba`, UDP
  audio) — **out of scope** (IC-910 has no audio-over-CAT).
- **Error codes (wire `RPRT -<n>`):** 1 EINVAL, 2 ECONF, 3 ENOMEM, 4 ENIMPL,
  5 ETIMEOUT, 6 EIO, 7 EINTERNAL, 8 EPROTO, 9 ERJCTED, 10 ETRUNC, 11 ENAVAIL,
  12 ENTARGET, 13 BUSERROR, 14 BUSBUSY, 15 EARG, 16 EVFO, 17 EDM, 18 EDEPRECATED,
  19 ESECURITY (password), 20 EPOWER (rig off), 21 ELIMIT, 22 EACCESS.
- **Power gating:** with the rig off, nearly every command returns `RPRT -20`
  except a whitelist (dump_caps/dump_conf/dump_state/chk_vfo/powerstat/
  client_version/set_vfo_opt).
- **Locking:** no separate LOCK/UNLOCK commands; locking = `\set_lock_mode 1|0`,
  which in rigctld suppresses mode changes only (freq/PTT unaffected). Upstream
  hard errors can trigger close+reopen of the rig up to 3 times.
- **No server push on the control channel:** no async PTT/DCD events, no ping/
  keepalive; DCD/PTT are poll-only. (Our WS surface is strictly richer here.)
- **Quirks:** `\set_channel` may be a multi-line interactive exchange (server
  prompts for bank/freq/mode read from the socket); frequencies are decimal Hz on
  set, integer Hz on get; mode/passband tokens are case-sensitive Hamlib strings;
  `set_mode` passband `-1` = don't change; max arg token 511 chars, command name 32.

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
| D11 | rigctld daemon (C, separate process) | Exists upstream | Native Go implementation inside our server (§1.5); single binary serves Web/WS + rigctld + CLI parity over one shared state engine; WS push events where rigctld is poll-only |

## 3. Architecture

```
Browser Web UI (SPA: panels per LCD function)   Standard clients (fldigi, qsstool,
   │  REST + WebSocket (push events)                  flrig, rigctl -m netrigctl…)
   │                                                    │
Go API server (stdlib net/http or chi; gorilla/websocket)
   ├── internal/api/        HTTP handlers + WS hub
   └── internal/rigctld/    TCP 4532 line-protocol listener: parser/dispatcher,
                            RPRT responses, ERP, handshake (chk_vfo/dump_state),
                            power gating, lock mode, per-connection goroutines
   │  (both surfaces dispatch into the same command interface)
Rig State Engine — authoritative cache, command queue (single writer = daemon-wide
   serialization rigctld already imposes), transceive event reconciliation,
   conflict detection, reconnect resync; WS broadcast of state/PTT/DCD/meters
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
├── cmd/rigctrld/        # API server binary (Web/WS + rigctld listener)
├── cmd/rigctl-golang/   # rigctl-compatible CLI (conformance harness; also speaks
│                        # the wire protocol for rigctld conformance tests)
├── internal/civ/        # frame codec, BCD, command constants (pure Go, tested)
├── internal/rig/        # IC-910 rig model: caps, state engine, op mapping
├── internal/rigctld/    # wire protocol: line parser, dispatcher, ERP, RPRT,
│                        # dump_state/dump_caps emitters, error-code mapping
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

### Phase 2 — rigctld wire protocol (D11)
7. `internal/rigctld`: line reader (LF/CRLF), command tokenizer, dispatcher over
   the shared command interface; response writer incl. error-code mapping to
   Hamlib codes (§1.5 table); **default = modern `RPRT` responses**, with a server
   flag (e.g. `--legacy-responses`) switching output to Hamlib 4.x `OK`/`ERR`
   format for old clients; per-connection goroutines with a 128-client cap;
   unknown commands stay **silent** (upstream-matching, decided); `#` comments
   consumed silently; `?` dumps help without RPRT.
8. Handshake + discovery: `\chk_vfo` (bare 0/1), `\dump_state` protocol-v1 fixed-
   position emitter generated from our IC-910 caps, `\dump_caps`, `\hamlib_version`,
   `\client_version`; VFO-mode (`-o`) token handling incl. `\set_vfo_opt`.
9. Full command table (§1.5) mapped to CI-V ops: freq/mode/split/rit/xit/ts, PTT/
   DCD poll, rptr shift/offs, CTCSS/DCS tones+SQL, vfo/mem/bank/channel (incl.
   multi-line `\set_channel`), scan/vfo_op, func/level/parm, ant, trn, reset,
   powerstat (+power gating whitelist → `RPRT -20`), send_morse/stop/wait, DTMF,
   info, conf get/set, lock mode; ERP for every command (punct-prefix detection,
   per-command auto-reset, `+` vs single-line separators).
10. Daemon ops: `\pause`, `\halt`, `\password <md5>` auth mode (constant-time MD5
    compare, per-connection gate with the exact upstream exemption list —
    chk_vfo/get_vfo/password/streaming; all other commands → `RPRT -19` until
    authenticated), enabled via server config exactly like upstream `-A`,
    off by default; `\set_cache`/`\get_twiddle` as no-op-with-correct-response
    where the feature is meaningless for a CAT rig. Parity rule: anything a client
    can send to upstream must get an equivalent answer from us.
- **Milestone:** real clients work unmodified — `rigctl -m netrigctl -s localhost`
  full command script, fldigi/qsstool frequency+mode control against our daemon,
  with upstream `rigctld` as the reference oracle (same commands → same responses
  incl. RPRT codes and ERP shapes); diff recorded in docs.

### Phase 3 — Delta features (D1–D10)
11. RIT/XIT full implementation (D1).
12. Satellite suite: SATMODE on/off, sat-memory select + read/write (10 memories),
    uplink/downlink pairing, SWP per-link tuning enable/disable (D2).
13. Bandscope panel: ON/OFF + sweep interval (3/5/10 s); optional simulated-sweep
    visualization; explicit "no real waterfall on this rig" note in UI (D3).
14. Live meters: S/SWR/ALC/COMP polling into WS stream (D7, D9).
15. Memory manager: per-band channel tables (99 + 6 edges + call), blank-channel
    handling, JSON import/export of our own structured records (D4, D10).
16. Extended menu parity: AGC speed, APF, NOTCH, dial lock, VOX gain/delay/
    anti-VOX, backlight/sleep/contrast/brightness via `C_CTL_MEM` parameter
    subcommands; RTTY exposure with firmware flag (D5); DCS probe + support (D6).
17. State-engine hardening: optimistic UI, conflict detection on radio-button
    changes mid-session, full re-read resync on WS reconnect (D8).

### Phase 4 — Web UI (parallelizable from Phase 3)
18. SPA panels: MAIN VFO, SUB VFO, Split/Duplex, Memory, Satellite, Functions/
    Menu, Meters + Scope, Settings. Big-button keyboard-friendly layout for
    field use; dark theme matching the LCD aesthetic.
19. Offline tolerance: service worker caches last-known state; STALE banner on
    WS drop; reconnect resync (ties to 17).

### Phase 5 — Satellite tracking (done)
20. SatNOGS DB catalog and CelesTrak element sets mirrored into SQLite with background
    sync (`internal/satdb`); catalog filters incl. an IC-910 duplex filter; one-click
    import into the operating catalog.
21. SGP4 pass prediction, look angles, ground tracks and footprints (`internal/orbit`),
    validated against the Vallado reference implementation.
22. Doppler tracker (`internal/tracker`): AOS pre-positioning, operator-following on the
    downlink, pause on foreign uplink changes, stop at LOS, simulation under
    `--read-only`; never touches PTT.
23. Tracking page: world map, sky plot, IC-910-style frequency display, pass list,
    station from browser location / grid / map.

## 5. Testing strategy
- **Unit:** frame codec BCD round-trips, ACK/NAK, mode/level byte maps — table-driven, pure Go.
- **Integration:** fake-rig stub emulating IC-910 responses; full API exercised without hardware.
- **Conformance (CLI):** `rigctl-golang` vs real `rigctl -m <ic910>` on a fixed script against the same rig; record diffs.
- **Conformance (rigctld wire):** golden-vector suite replayed against both our daemon
  and upstream `rigctld` (fake rig) — command table, ERP variants (`+`, `;`, `|`),
  handshake (`chk_vfo`/`dump_state` byte-exact diff), RPRT error codes incl. power
  gating (-20) and lock-mode behavior, unknown-command silence, multi-line
  `\set_channel`. Plus live-client smoke tests: `rigctl -m netrigctl`, fldigi,
  qsstool against the same rig; record diffs.
- **Protocol regression:** pin a captured transcript of upstream `rigctld`
  responses (Hamlib master) in `docs/` as the oracle fixture set.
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
5. **rigctld legacy vs modern responses (decided):** default to modern `RPRT`;
   `--legacy-responses` flag emits Hamlib 4.x `OK`/`ERR` for old clients.
   Verify the client set we care about (fldigi, qsstool, flrig, rigctl) during
   Phase 2 smoke tests and record which format each uses.
6. **Unknown-command behavior (decided):** match upstream — silent, logged to
   server stderr. Documented as a deliberate parity choice despite the deadlock
   risk for naive clients.
7. **Streaming commands (`0xb0`–`0xba`, UDP audio):** new in Hamlib master,
   meaningless for IC-910 (no audio over CAT). Non-goal: answer `RPRT -4`
   (ENIMPL) — the same answer upstream gives a rig without stream capability,
   which satisfies the parity rule.
