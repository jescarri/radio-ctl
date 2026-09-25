# Feature: IC-910 Phases 1+2+3 + rigctld wire protocol

Goal: implement `docs/PLAN.md` Phases 1, 2, and 3 in Go — full rigctl command
parity, the rigctld TCP 4532 wire protocol (D11), and the delta features (D1–D10)
— all dispatching into one shared state engine over a single CI-V writer.

## Hard constraints (maintainer-approved)

- **Build and test against the fake-rig stub first.** No live rig traffic until
  the maintainer explicitly approves a specific command.
- **NEVER send PTT / `set_ptt` to the real rig** without explicit per-command
  approval. Fake-rig PTT tests are fine; live PTT is gated on approval.
- Live connection reference: `rigctld -m 3044 -r /dev/ttyUSB0 -s 19200`
  (IC-910 = Hamlib model 3044, 19200 baud, CI-V addr default 0x60).
- Parity rule: rigctld surface must match upstream rigctld (Hamlib master) —
  every command, response shape, error code, handshake, daemon op.
- Modern `RPRT` responses by default; `--legacy-responses` emits Hamlib 4.x OK/ERR.
- Unknown commands: silent + logged to stderr (upstream-matching).

## Architecture (single shared dispatch surface)

```
cmd/rigctrld          API server binary (Web/WS + rigctld listener)
cmd/rigctl-golang     rigctl-compatible CLI (conformance harness; also speaks wire proto)
internal/civ          frame codec, BCD, command constants, byte maps (pure Go, tested)
internal/transport    serial (FTDI) transport + fake-rig stub; single-writer queue; transceive listener
internal/rig          IC-910 caps + authoritative state engine + op→CI-V mapping + Command interface
internal/rigctld      wire protocol: line parser, dispatcher, ERP, RPRT, dump_state/dump_caps, error codes
internal/api          HTTP handlers + WebSocket hub (both dispatch into rig.Command)
web/                  SPA (Phase 4 — out of scope this pass)
```

Both `internal/api` and `internal/rigctld` dispatch into the SAME `rig.Command`
interface. One writer goroutine serializes all CI-V frames (matches rigctld's
daemon-wide mutex). WS broadcast for state/PTT/DCD/meters.

## Tasks

### Phase 0 — foundation (keystone; must be coherent before leaf layers)
- [x] T1 `internal/civ` frame codec: BCD freq encode/decode, mode+passband bytes,
      level bytes, ACK(0xFB)/NAK(0xFA), timeout(1s)/retry(3); command constants.
      Table-driven unit tests (pure Go). — commit 342735f
- [x] T2 `internal/transport`: Transport interface, FTDI serial impl (8N1, baud cfg),
      single-writer FIFO queue, transceive listener goroutine; **fake-rig stub** that
      emulates IC-910 responses for CI-free tests. Tests. — commit 9afc0af
- [x] T3 `internal/rig`: IC-910 caps struct, authoritative state engine (cache + event
      invalidation), the shared **Command interface**, op→CI-V mapping. Tests. — commit 5adc284

### Phase 1 — rigctl command parity
- [ ] T4 Finalize shared Command interface covering full §1.2 table; document contract.
- [ ] T5 `internal/api`: HTTP handlers for full command table (freq/mode/vfo, PTT/DCD,
      split/duplex, levels, funcs, CTCSS/repeater, memory select/write/read/clear, scan,
      VFO ops, tuning step, attenuator, antenna, power, DTMF, Morse) + WS hub. Tests.
- [ ] T6 `cmd/rigctl-golang`: CLI speaking rigctl grammar (upper=set/lower=get), doubles
      as conformance harness; can also speak wire protocol against a daemon. Tests.

### Phase 2 — rigctld wire protocol (D11)
- [x] T7 `internal/rigctld`: line reader (LF/CRLF), command tokenizer, dispatcher over
      Command interface; RPRT + error-code mapping (§1.5 table); `--legacy-responses`;
      per-connection goroutines, 128-client cap; unknown→silent; `#` comments silent;
      `?` help no-RPRT. Tests. — commit 34b7726
- [x] T8 Handshake/discovery: `\chk_vfo` (bare 0/1), `\dump_state` protocol-v1 fixed-
      position emitter from IC-910 caps, `\dump_caps`, `\hamlib_version`,
      `\client_version`; VFO-mode (`-o`) token handling incl. `\set_vfo_opt`. Tests. — commit 8bc44fe
- [x] T7b Parity fix: rigctl short-form letters corrected to Hamlib (T/t=ptt, d/D=dcs,
      0x8b=dcd, p/P=parm). — commit feae038
- [ ] T9 Full command table → CI-V: freq/mode/split/rit/xit/ts, PTT/DCD poll, rptr
      shift/offs, CTCSS/DCS+SQL, vfo/mem/bank/channel (incl. multi-line `\set_channel`),
      scan/vfo_op, func/level/parm, ant, trn, reset, powerstat (+power gating → -20),
      send_morse/stop/wait, DTMF, info, conf get/set, lock mode; **ERP** for every command.
- [ ] T10 Daemon ops: `\pause`, `\halt`, `\password <md5>` (constant-time, exact upstream
      exemption list, `RPRT -19` gate, off by default), `\set_cache`/`\get_twiddle`
      no-op-with-correct-response. Tests.

### Phase 3 — delta features (D1–D10)
- [ ] T11 RIT/XIT full impl (D1): `C_CTL_RIT 0x21h` + `S_MEM_RIT` select; ±1 kHz SSB/CW, ±5 kHz FM.
- [ ] T12 Satellite suite (D2): SATMODE on/off, sat-mem select + read/write (10), uplink/downlink pairing.
- [ ] T13 Bandscope panel (D3): ON/OFF + sweep interval (3/5/10 s); "no real waterfall" note.
- [ ] T14 Live meters (D7, D9): S/SWR/ALC/COMP polling (`C_RD_SQSM 0x15h` subs) into WS stream.
- [ ] T15 Memory manager (D4, D10): per-band channel tables (99 + 6 edges + call), blank-channel
      handling, JSON import/export of structured records; memory clear with confirmation.
- [ ] T16 Extended menu parity: AGC/APF/NOTCH/dial-lock/VOX gain+delay/anti-VOX/backlight/sleep/
      contrast/brightness via `C_CTL_MEM`; RTTY exposure w/ firmware flag (D5); DCS probe (D6).
- [ ] T17 State-engine hardening (D8): optimistic UI, conflict detection on radio-button changes
      mid-session, full re-read resync on WS reconnect.

## Evidence log

- 2026-09-24: Feature created from docs/PLAN.md. Maintainer decisions: fake-rig first;
  live read/write only with explicit per-command approval; PTT never without approval.
  Sequence chosen: build all phases against fake rig, then gated live testing.
- 2026-09-24: rigctld core (T7) + handshake emitters (T8) complete; parity letters
  fixed (feae038). Authoritative command table extracted from Hamlib rigctl_parse.c
  lines 318-437 (all short-form letters + hex-escape codes 0x87/0x8b/0x90-0x98/
  0xa0-0xaa/0xf0-0xf6). REMAINING: T9 (full command table incl. hex-escape cmds,
      multi-line set_channel, ERP per cmd), T10 (daemon ops pause/halt/password/cache/
      twiddle/lock_mode), T5 (internal/api HTTP+WS), T6 (cmd/rigctl-golang CLI),
      T11-T17 (Phase 3 delta wiring — mostly stubbed in rig already).
- 2026-09-24: Foundation T1-T3 complete on branch feature/ic910-phases-1-2-3.
  Ground truth pulled from local Hamlib (../Hamlib):
  real CI-V frame is `FE FE addr ctrl cmd [sub] data FD` (NOT the plan's AA..AA note);
  BCD freq = little-endian packed nibbles, 10 digits/5 bytes; CTCSS = 3-byte
  big-endian BCD tenths-of-Hz. Fixed worker bugs: FromBCD scale init (0->1),
  push-frame parser sub-vs-data for C_SND_FREQ. All tests pass -race; go vet clean.
  PTT gated by PTTPolicy (block honored, no wire/cache change). FakeRig = CI-free oracle.
