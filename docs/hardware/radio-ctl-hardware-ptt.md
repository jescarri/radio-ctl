# radio-ctl hardware PTT (`--ptt rts-dtr`)

How radio-ctl keys the IC-910H through the RTS ∧ ¬DTR gate on DATA MAIN pin 3, how it was
tested, and what broke along the way. The circuit and the reasons for it are in
[`ic910-ptt-correction.md`](ic910-ptt-correction.md); the gate's own acceptance run is in
[`rework-acceptance/results/2026-11-22/`](rework-acceptance/results/2026-11-22/RESULTS.md).

## Why

Keyed with CI-V `1C 00 01`, the IC-910H transmits a carrier but ignores the audio on DATA
IN, so APRS frames went out as blank carriers (correction doc §1). Grounding DATA MAIN
pin 3 (PTTP) selects the DATA audio. radio-ctl drives pin 3 through a two-transistor gate
that conducts only while the CI-V cable's **RTS is asserted and DTR is released**, a state
no port open, close, crash or unplug produces.

## Using it

```bash
./bin/radio-ctl --device /dev/ttyUSB0 --allow-transmit --ptt rts-dtr \
  --squelch hardware --audio-capture hw:CARD=CODEC --audio-playback hw:CARD=CODEC
```

- `--ptt cat` (default) keeps CI-V keying; `--ptt rts-dtr` needs `--allow-transmit` and a
  serial `--device` (refused with `--fake-rig`).
- The startup log says `ptt=rts-dtr`.
- Every path that keys (TX arbiter for TNC and voice, rigctld `T 1`, `PUT /api/v1/ptt`)
  goes through `rig.Session.SetPTT`, so all of them use the gate.
- Before connecting the radio: install the ModemManager ignore rule
  ([`rework-acceptance/README.md`](rework-acceptance/README.md)) and set the radio's
  time-out timer to 3 min.

## How it works

```
 Session.SetPTT(on)                                        internal/rig/cmd_core.go
   ├─ --allow-transmit?            no → ERJCTED            (interlock 1)
   ├─ TX arbiter interlock         another owner → ERJCTED
   └─ PTTKeyer set? ── no ──▶ CI-V 1C 00 0x (old path)
          │ yes
          ▼
 setPTTLine(on)                                            internal/rig/ptt.go
   ├─ keyer.SetPTTLine(on)  ──────▶ Serial.SetPTTLine      internal/transport/ptt.go
   │                                  ├─ HardwarePTT off and on=true → refused (interlock 2)
   │                                  ├─ DTR asserted and on=true    → refused
   │                                  └─ TIOCMBIS RTS / TIOCMBIC RTS (one USB request)
   └─ poll CI-V 1C 00 (read only) every 10 ms, up to PTTConfirm (250 ms)
        ├─ radio agrees → done
        └─ no agreement → drop RTS, return EIO "not confirmed"
```

On the serial port (`internal/transport/serial.go`), every open and reopen:

| Step | Why |
|---|---|
| `TIOCEXCL` | Other non-root opens get `EBUSY` while radio-ctl holds the port (ModemManager, stray scripts) |
| `HUPCL` in termios | The kernel releases RTS and DTR on the last close, including `kill -9` |
| `TIOCMBIC RTS\|DTR` | The open left both asserted ("both" state, safe); release them so the gate starts idle |

`Close()` releases both lines and clears `TIOCEXCL` before closing.

All modem-control ioctls go through `SyscallConn().Control` instead of `f.Fd()`; see
"Bugs found" below.

## Code map

| File | What |
|---|---|
| `internal/transport/ptt.go` | `SetPTTLine`, `PTTLine`, line release on open; ioctl seam for tests |
| `internal/transport/serial.go` | `HardwarePTT`, `TIOCEXCL`, `HUPCL`, release on open/close, `control()` |
| `internal/rig/ptt.go` | `PTTKeyer`, `setPTTLine` with the CI-V read-back confirm |
| `internal/rig/rig.go` | `Config.PTTKeyer`, `Config.PTTConfirm` |
| `internal/txarb/txarb.go` | Refuses a lease while the playback device isn't running |
| `cmd/radio-ctl/main.go` | `--ptt` flag and its validation |

## Tests

| Test | Where | Runs against |
|---|---|---|
| Open releases lines, sets `HUPCL`, is exclusive; key/unkey; refusal without `HardwarePTT`; refusal with DTR asserted; close unkeys; reopen after close; pty without RTS/DTR rejected | `internal/transport/ptt_test.go` | fake FTDI (ioctl seam) over a pty |
| Keys through the line with no CI-V PTT write; refused without `--allow-transmit`; unconfirmed key dropped; line failure; unconfirmed unkey reported | `internal/rig/ptt_test.go` | FakeRig + fake keyer |
| Lease refused when the playback device never opens | `internal/txarb/txarb_test.go` | FakeRig |
| `--ptt` flag validation | `cmd/radio-ctl/main_test.go` | — |
| Real FTDI sequence, open/close ×20, SIGKILL while keyed | `internal/transport/ptt_hw_test.go` (`-tags hardware`) | **bench only, radio disconnected** |

Hardware test, on the bench with the PSU pull-up on pin 3 and the radio unplugged:

```bash
RADIOCTL_HW_PTT_DEVICE=/dev/ttyUSB0 go test -tags hardware -run HardwarePTT -v ./internal/transport
# crash case (kills the test binary on purpose):
RADIOCTL_HW_PTT_DEVICE=/dev/ttyUSB0 RADIOCTL_HW_PTT_CRASH=1 go test -tags hardware -run HardwarePTTCrash -v ./internal/transport
```

`RADIOCTL_HW_PTT_SYNC=<dir>` makes each step wait for `<dir>/ack-<n>` so a script can read
the scope; without it each step holds `RADIOCTL_HW_PTT_HOLD` (default 3 s).

## Results

### Bench (radio disconnected), 2026-11-22

Full tables, captures and screenshots:
[`rework-acceptance/results/2026-11-22-radio-ctl/`](rework-acceptance/results/2026-11-22-radio-ctl/RESULTS.md).

| Check | PTTP |
|---|---|
| Open without `HardwarePTT`; key attempt refused | 5.00 V |
| Open → key → unkey → key → close → reopen | 5.00 / **0.427** / 5.00 / **0.427** / 5.00 / 5.00 V |
| 20 open/close cycles, C4 armed on a falling edge | never triggered |
| `SIGKILL` while keyed | 0.427 → 5.00 V |

### On the radio (dummy load first), 2026-11-22

| Time | Event |
|---|---|
| 18:37:21 | APRS message from the TNC tab: `tx: granted owner=tnc` (gate keyed, radio confirmed PTT on over CI-V) |
| 18:37:22 | `tx: released keyed_for=1.12s` |
| 18:37:26 | **VA7RCV-7 (HT) acked the message (`ack8`)**: DATA IN audio went out, unlike CI-V keying |
| 18:38:27–28 | Second message, keyed 1.119 s, acked (`ack9`) |
| 18:42–18:43 | Browser voice PTT: 7 key/unkey cycles, 283–945 ms each, all released cleanly |

## Bugs found on the way

1. **`f.Fd()` kept the port open after `Close()`** (bench). `Fd()` switches an `*os.File`
   to blocking mode; the CI-V reader goroutine then sat in `read(2)` holding the tty, so
   `Close()` didn't really close it. With `TIOCEXCL` the next open failed with `EBUSY`, and
   `HUPCL` couldn't fire on a clean close. Fix: ioctls through `SyscallConn().Control`;
   `Close()` also clears `TIOCEXCL`. Test: `TestReopenAfterClose`.
2. **TX lease granted with no playback device** (first on-air try). A mistyped
   `--audio-playback hw:CARD=CODE` left the player retrying forever, but the arbiter only
   checked that a player was configured. Keyed, the radio sent a 30 s blank carrier: the
   TNC audio couldn't drain, so the frame-end unkey never came and the arbiter's 30 s
   time-out released it. Fix: the lease is refused while the player isn't running. Test:
   `TestDeniedWithoutPlaybackDevice`.
3. **Browser audio randomly silent** (not PTT, found in the same session). Both WebRTC
   tracks share one stream id, so the UI fed each band's WebAudio node the same two-track
   `MediaStream`. `createMediaStreamSource` picks the track whose id sorts first (random
   UUIDs), so about half the sessions played SUB (squelched) on both bands. Fix: one
   `MediaStream([track])` per band (`ui/src/lib/audio.svelte.ts`). Verified in headless
   Chromium: before, 2 of 5 sessions silent; after, 10 of 10 with distinct per-band audio.

## Open items

- Keyed PTTP reads ~0.43 V on the bench, with all channels shifted by the same amount
  (likely a scope-ground offset; see the gate results, note 1).
- Gate turn-on measured 6.3 ms vs ~1.1 ms in the earlier bench build.
