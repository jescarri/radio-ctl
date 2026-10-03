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

## Go package layout (current)

The keystone interfaces below replaced the original `rig.Command` sketch after the
2026-09 parity audit (see docs/COMMISSIONING.md and docs/COMMANDS.md):

- `internal/civ` — framing (`BuildFrame`, `SplitFrame`, `IsAsync`), BCD codecs
  (`ToBCD`/`FromBCD` little-endian for frequencies and offsets, `ToBCDBE`/`FromBCDBE`
  big-endian for levels, tones and memory numbers), constants, and the frame classifiers
  `IsReadOnlyFrame` / `IsPTTWrite` / `IsTransmitFrame`.
- `internal/transport` — `Transport{Transceive(frame) (Reply, error); SetAsyncHandler; Close}`.
  `Link` implements Hamlib `icom_one_transaction` + `icom_transaction`: a reader
  goroutine splits the byte stream into frames (FE FE … FD|FC, preamble repair), sends
  broadcasts (to 0x00) to the async handler, and offers the rest to the one in-flight
  transaction, which discards its own echo, ignores other controllers' traffic and
  replies to other commands, treats the 6-byte `FB`/`FA` frames as ACK/NAK, requires the
  command (and sub-command) to match, drains stale replies before sending, and retries
  timeouts/collisions (1 s, 3 retries). `Guard`s (`ReadOnlyGuard`, `NoTransmitGuard`)
  refuse frames before they are written. `Serial` = `Link` over termios2 with automatic
  reopen; `FakeRig` = byte-level emulator of the commissioned radio; `OpenPTY` for
  pty-based tests and `civ-guard`.
- `internal/rig` — `Rig` + `Session`. Every operation runs inside `Rig.Do(func(*Session))`
  under one operation lock (rigctld's global mutex), so multi-frame sequences
  (select VFO → set → restore) are atomic. `Rig.DoHamlib` sessions apply Hamlib
  `vfo_fixup` (Main/Sub → A/B outside satellite mode) for the rigctld surface. Errors are
  `*rig.Error{Code}` carrying Hamlib codes (`rig.CodeOf`). Radio-pushed frames reconcile
  the cache and publish `rig.Event`s on the `Bus`.
- `internal/rigctld` — port of `rigctl_parse.c`/`rigctld.c` (stream parser, `test_list`
  table, handlers, ERP, handshake, password, VFO mode).
- `internal/api`, `internal/preset`, `internal/rigctlclient`, `web/` — modern surfaces.
- `internal/audio` — the audio hub (ADR-0002). A `Source` captures 48 kHz stereo in
  10 ms blocks (L = MAIN, R = SUB). Backends: pure-Go `yobert/alsa` ioctls,
  `arecord`/`aplay`, or `FakeSource`. Each block fans out to bounded `Tap`s that never
  block the card: Direwolf UDP, WebRTC, and the recorder (`withTX` adds the DATA IN
  audio). Per-band gates come from the software squelch or the FTDI lines, and are
  bypassed in satellite mode. The `Player` feeds Line-Out L from one `TXSource`
  (`VoiceSource`, `LoopbackSource`) or silence; `Release` drains before unkey.
- `internal/txarb` — the TX arbiter. It holds one lease (voice or TNC) and checks it
  against `--allow-transmit`, the operator switch, the callsign and TNC mode. It runs
  the dead-man and TOT timers. Key order: PTT on → gate. Unkey order: drain → gate →
  PTT off → read back. It installs `rig.SetPTTInterlock`, so every other PTT path is
  refused during a lease.
- `internal/rtc` — Pion WebRTC sessions: main/sub tracks, the mic and the `ptt` data
  channel. Codec is PCMU, with one ICE UDP port.
- `internal/ax25` — AX.25 frame codec (addresses with H bits, control field, TNC2 text).
- `internal/aprs` — APRS parser (positions, compressed, Mic-E, objects, items, status,
  messages/acks, weather, telemetry, NMEA, third-party) and builders; `decode_aprs` is the
  test oracle.
- `internal/tnc` — the Direwolf TNC (ADR-0001). It renders the profile into a
  `direwolf.conf` that has **no PTT line**, supervises the process, and runs the AGW client
  (`tnc/agw`). On top of that it keeps the station database, messaging (retries, acks,
  dedup) and connected sessions. Direwolf's TX audio arrives over a FIFO (ALSA `file`
  plugin). The keyer asks the arbiter to key when audio appears and to unkey once it has
  played.
- `internal/transport/modem.go` — FTDI squelch lines (TIOCMGET/TIOCMIWAIT; no CI-V
  traffic, RTS/DTR untouched).

## Testing rules
- Tests never open /dev/ttyUSB0. They use `FakeRig` (in-memory or over a pty).
- Live validation is read-only and goes through `civ-guard`; never send PTT/transmit
  commands to the real radio.
- `go build ./...`, `go vet ./...` and `go test -race ./...` must pass.
- Direwolf must never get a PTT configuration (`TestRenderHasNoPTT`). A Hamlib `PTT RIG 2
  host:port` was tried, and Direwolf 1.7 / Hamlib 4.6 used `localhost:4532` instead,
  reaching a live daemon. Integration tests (`internal/tnc/direwolf_test.go`, real
  Direwolf, FakeRig) also assert that Direwolf talked to no rigctld.
- Audio and arbiter tests use `FakeSource`/`NullSink` and FakeRig. The hardware test
  (`-tags hardware`, `RADIO_CTL_AUDIO_DEV=hw:CARD=CODEC`) only *captures* from a real card.

## Web console UI constraints
- **The radio panel is shown only on the tabs where the radio is operated**
  (receive/transmit): Radio, Tracking and TNC. Configuration tabs (Repeaters,
  Satellites, Settings) have no radio panel and no PTT. There is one front panel
  (`ui/src/components/radio/FrontPanel.svelte`: keys, LCD, dials, knobs, memory, the
  keyboard map in `ui/src/lib/keyboard.ts`), owned by the app shell (`App.svelte`,
  `OPERATING`). The shell shows it at the top of those tabs; a tab that needs it elsewhere
  receives it as the `radioPanel` snippet and places it — it never re-implements, trims
  or duplicates the radio display. The audio bar stays on every tab (listening survives
  tab changes), but offers PTT only on the operating tabs. Tabs add only their own views (the Tracking page's Doppler table, not
  a second radio LCD).
- Tracking page order: satellite selection, channel selection, uplink tone, the radio
  panel, then everything else (Doppler/passband tuner, map, sky plot, passes).
- Front-panel keyboard shortcuts are global and mean the same on every tab. A tab's own
  shortcuts must not reuse them (digits, arrows, `Tab`, `M N D T S X`, `PgUp/PgDn`,
  `Enter/Esc/Backspace`, `?`); widgets that need such keys handle them only while
  focused and stop propagation (e.g. the channel cards).
- Covered by the e2e tests "the front panel is on the operating tabs only, and works the same there"
  and "tracking page order: satellite, channels, tone, radio, the rest".
