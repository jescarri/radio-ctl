# IC-910H PTT correction: key through the DATA socket, not CI-V

- **Status:** rev 3 (2026-11-22). Gate built and bench-accepted ([results](rework-acceptance/results/2026-11-22/RESULTS.md)); radio-ctl support implemented as `--ptt rts-dtr` (§6, [bench run](rework-acceptance/results/2026-11-22-radio-ctl/RESULTS.md)). Not yet keyed on the radio (§7.2–7.4). Supersedes the "PTT: CAT only" decision in the [audio interface doc](ic910-audio-interface.md) (TL;DR and §6) and the keying assumption in [ADR-0001](../adr/0001-direwolf-integration.md) §3 / [ADR-0002](../adr/0002-audio-streaming-webrtc.md).
- **Related:** [bench validation report, 2026-10-18](validation-2026-10-18.md); Dire Wolf [Radio Interface Guide](https://github.com/wb2osz/direwolf-doc/blob/main/Radio-Interface-Guide.pdf) §7.1 (serial-port PTT, p. 18).

## TL;DR

| | |
|---|---|
| **Problem** | Keyed with CI-V `1C 00 01`, the IC-910H **transmits a carrier but ignores the audio on DATA IN** (MAIN pin 1). APRS messages go out as silent carriers |
| **Cause (working theory)** | The radio picks its modulation source from **how it was keyed**. CI-V PTT behaves like a front-mic key-up, so the rear DATA audio is not used |
| **Decision** | Key by **grounding DATA (MAIN) pin 3 (PTTP)** through a **two-transistor gate driven by the CI-V cable's RTS and DTR lines**. It keys **only** when RTS is asserted **and** DTR is not, a pattern that no port open, default program, boot, crash or unplug produces (§3) |
| **Backstops** | radio-ctl's TX arbiter (dead-man 500 ms, TOT 30 s data / 180 s voice); the radio's own **time-out timer set to 3 min** (front panel; not settable over CI-V) |
| **Not chosen** | CBUS GPIO (stays keyed if radio-ctl crashes, and needs an EEPROM flash), plain RTS (keys whenever any program opens the port), opto variant (same logic, weaker drive), audio-tone VOX, CI-V TOT (no such command). See §5 |
| **Until it's built** | **Keep "TNC may transmit" off** and don't key voice. Every CI-V key-up is a blank carrier on a shared channel |

## 1. What was observed (2026-10-18, live IC-910H)

Setup: radio-ctl with `--audio-capture hw:CARD=CODEC --audio-playback hw:CARD=CODEC --squelch hardware --allow-transmit`, the APRS profile on MAIN (144.390 MHz FM), set mode "9600" OFF. The operator sent APRS messages from the TNC tab to their own HT (VA7RCV-7).

| Evidence | Source | Meaning |
|---|---|---|
| `tx: granted owner=tnc kind=tnc` → `tx: released … keyed_for=0.96–2.2s`, several times | radio-ctl log | **The radio keyed** on CI-V `1C 00 01` and unkeyed cleanly |
| The HT heard **only the key-up**: a carrier with no AFSK | operator | The radio did not modulate |
| TX meter during every key-up: **RMS −3.0 dBFS, peak −0.0 dBFS**, `source: tnc` (`GET /api/v1/audio`, polled at 10 Hz) | radio-ctl | Direwolf's AFSK reached the card's output at full scale |
| ALSA `PCM` at 100 % (0 dB) during the test | `amixer` | No mixer attenuation (an earlier attempt at 82 % was also silent) |
| Card at full scale into the TX cable gives **108 mV rms / 300 mV p-p at pin 1**, ≈ 99 mV rms with DATA IN's load | [validation report](validation-2026-10-18.md) §3.2 | DATA IN was getting about the radio's 100 mV nominal level |
| Direwolf's SUB channel decoded our own packets at `audio level = 0` | Direwolf log | The AFSK was well-formed (a faint copy leaked into the card's other input) |

**Conclusion: CI-V PTT keys the transmitter, but the DATA-socket audio path is not selected.** The level, the cable and the software path are all proven, so the gap is in the radio's internal routing.

## 2. External claims, checked

The operator asked another assistant (Gemini). Its answers, checked one by one:

| Claim | Status here |
|---|---|
| "The IC-910H does not support PTT via CI-V" | **Contradicted.** `1C 00 01` keys this unit (§1), and `1C 00` (read PTT) answers (live probe 2026-09-29). It keys, but without DATA audio |
| "Audio input follows the keying source: front mic → mic audio; ACC SEND → ACC audio; DATA pin 3 → DATA audio. CI-V keying behaves like a mic event" | **Consistent with §1** and the basis of this design. **Confirm with test §7.3 before building** |
| "DATA sockets: pin 3 is PTT on both MAIN and SUB" | **Wrong for this radio.** The SUB DATA socket is receive-only and its pin 3 is **NC** (manual pp. 12–13, [pinout](ic910-audio-interface.md#1-what-the-radio-provides-ic-910h-manual-pp-1213-5254)). Keying is on **MAIN pin 3 only** |
| "Time-out timer: OFF, 3, 5, 10, 20, 30 min, transmit set mode" | **Matches the manual** (the set-mode text quoted from the IC-910 manual on QRZCQ). Settable only from the front panel: radio-ctl's IC-910H CI-V table (from Hamlib) has `1A` sub-commands 00–04 and 06–08 only, with no set-mode or TOT command |
| "Set mode `ACC.t-AF` HI/LO sets the rear-input sensitivity" | **Unverified**: not in the manual pages this project cites. Not needed: DATA IN already gets ≈ 100 mV |
| "'9600' ON → flat 1.0 V p-p input" | Partly matches: with 9600 ON, DATA IN feeds the 9600 limiter at 0.4 V p-p (manual p. 54). Irrelevant: **9600 is OFF** |
| "Use RTS/DTR keying or a SignaLink-style VOX" | Dire Wolf's guide agrees on RTS with caveats (§5) and advises against the radio's VOX |

Untested alternative: the ACC(1) **pin 4 MOD** input is *"always applied to the modulation circuit"* (p. 53). If that holds under CI-V PTT, no keying hardware would be needed. The operator chose DATA-socket keying.

## 3. Requirements for the PTT line

1. **Off by default:** radio-ctl not running, cable unplugged or unpowered, USB enumerating, host booting or rebooting.
2. **Off on failure:** crash, `kill -9`, USB disconnect.
3. **Immune to other software opening `/dev/ttyUSB0`:** ModemManager (**active on this host; udev marks the port `ID_MM_CANDIDATE=1`**), pyserial scripts (default `rts=True, dtr=True`), `minicom`, Hamlib, the bench line reader from the validation report.
4. **One owner:** only radio-ctl's TX arbiter keys, gated by `--allow-transmit` and its interlocks. **Never Direwolf/Hamlib PTT** (the 2026-10-02 incident).
5. **Verified:** every key and unkey is confirmed by reading CI-V `1C 00` back.
6. **Electrically safe for the radio:** pin 3 is only ever pulled to ground through a saturated transistor, never driven with a voltage.
7. **Backstopped:** a hung radio-ctl that holds the line must be cut off by something outside it (the radio's TOT).

## 4. Design: RTS ∧ ¬DTR two-transistor gate → DATA MAIN pin 3

### 4.1 Why this pattern

The FT232R's RTS# and DTR# outputs are **active-low TTL**. "Asserted" (the `TIOCM_RTS`/`TIOCM_DTR` bit set) puts the pin at **0 V**; released puts it **high** (5 V on this board: the VCCIO jumper is on 5V). The kernel's `ftdi_sio` driver (v6.14) changes them with **one** `SET_MODEM_CTRL` USB request carrying both bits, in all three cases: on open (asserts both), on close when `HUPCL` is set (releases both), and from `TIOCMSET`/`TIOCMBIS`/`TIOCMBIC`. So the lines move together and never pass through an intermediate state.

| Situation | RTS pad | DTR pad | Keys? |
|---|---|---|---|
| Cable unplugged / FTDI unpowered | 0 V | 0 V | no: the gate has no supply (§4.2) |
| Port closed, boot, after reboot | high | high | **no** |
| **Any program opens the port** (kernel asserts both) | low | low | **no** |
| pyserial / minicom / ModemManager defaults | low | low | **no** |
| **radio-ctl keys** (RTS asserted, DTR released) | **low** | **high** | **YES** |
| radio-ctl crashes or is killed while keyed (close + `HUPCL` releases both) | high | high | **no**: unkeys at once |
| radio-ctl hangs while keyed | low | high | yes, until the radio's TOT (3 min) |
| A program deliberately configured "RTS on, DTR off" (e.g. Dire Wolf `PTT … RTS -DTR`) | low | high | yes. Only a deliberate configuration does this; see §6.2 |
| DTR asserted, RTS released | high | low | no |

This is the "opposite polarity" option in Dire Wolf's guide (*"Some interfaces want RTS and DTR to be driven with opposite polarity"*). Their §7.1 warns that plain RTS PTT is *"NOT a very good approach"* because the line can come up asserted. The opposite-polarity gate removes that failure, because "both asserted" never keys.

### 4.2 Circuit

The PNP is **powered from the DTR pad itself**: it can only conduct when DTR is high *and* RTS pulls its base low. It then turns on the NPN, which grounds PTTP.

```
 DTR pad ────────────────┬──────────────┐
                         │              │ E
                   [ R_BE 100 kΩ ]   ( Q1 BC557, PNP )
                         │              │ B            D1 1N4001: anode → Q1 base,
 RTS pad ──[ R1 47 kΩ ]──●──────────────┘              cathode → Q1 emitter
                                        │ C            (reverse-bias clamp)
                                  [ R2 10 kΩ ]
                                        │
                                        ●─────────── B ( Q2 BC547, NPN ) C ──▶ DATA MAIN pin 3 (PTTP)
                                        │                              E
                                 [ R3 47 kΩ ] [C1 1 nF]                │
                                        │       │                      │
 FTDI GND ──────────────────────────────●───────●──────────────────────●──── DATA MAIN pin 2 (GND)
```

| Part | Value | Role |
|---|---|---|
| Q1 | **BC557** (PNP, TO-92) | Upper half of the gate: on only when V(DTR) − V(RTS) > ≈ 0.65 V |
| Q2 | **BC547** (NPN, TO-92) | Pulls PTTP to ground; sinks tens of mA, far more than any PTT line needs |
| R1 | 47 kΩ | Q1 base drive from RTS, ≈ (5 − 0.65) / 47 k ≈ 90 µA |
| R_BE | 100 kΩ | Holds Q1 off when RTS isn't driven low |
| R2 | 10 kΩ | Q2 base current ≈ (5 − 0.2 − 0.65) / 10 k ≈ 0.4 mA. The DTR pad supplies about 0.5 mA in total |
| R3 | 47 kΩ | Holds Q2 off against leakage |
| D1 | 1N4001 | When RTS is high and DTR low, Q1's base sits 5 V above its emitter, at the BC557's 5 V reverse limit. D1 clamps it to ≈ 0.6 V. Low-current, slow clamp — any silicon diode works (1N400x rectifier or 1N4148 signal); orientation is what matters |
| C1 | 1 nF | RF immunity near a 100 W rig (as on the squelch buffers) |
| C2 | **4.7 µF**, Q2 base → GND | Debounce / glitch filter. **Bench 2026-11-15 (C2 = 4.7 µF): a 1 ms RTS-low glitch is REJECTED — PTTP holds at 4.90 V, no key (PASS).** Turn-on ≈ 1.1 ms, TX tail ≈ 9 ms (R3·C2 decay ≈ 200 ms). Note: turn-on is limited by Q3's charge current, not R2·C2, so it barely grew from the 1 µF case (0.84 ms) — the bigger cap works by shrinking the base's voltage excursion during the glitch, not by lengthening turn-on. The ~4.4× longer tail confirms C2 ≈ 4.7 µF. Margin is ~10 % (rejection threshold ≈ turn-on ≈ 1.1 ms vs the 1 ms glitch); for robust multi-ms margin raise R2 rather than C2. (The earlier 1 µF build keyed on a 1 ms glitch — FAIL.) See [docs/hardware/ptt-bench/](ptt-bench/README.md). |

- TO-92 pinout for both transistors: **flat face toward you, legs down: C – B – E**.
- All grounds are one node: FTDI GND, Q2's emitter, R3, C1 and DATA MAIN pin 2. The CI-V and DATA grounds are already common chassis ground (validation report §4).
- **RTS and DTR pads** are on the board's right-hand edge (DTR also on the 6-pin header). CTS and DSR stay as the squelch inputs. TXD/RXD (with the CI-V diode) are untouched.
- The MAIN plug becomes **5 wires** (pins 1, 2, 3, 5, 6). The design doc's "insulate pin 3" note no longer applies to MAIN; the SUB plug's pin 3 stays insulated (NC).

### 4.3 Prerequisites

- **EEPROM inversion bits.** The FT232R EEPROM can invert RTS/DTR (`invert_rts`, `invert_dtr`). That would flip the table above. Run `sudo scripts/ftdi-eeprom-backup.sh` (read only) and confirm both are **off**. The bench test in §7.1 proves the real pad levels in any case.
- **The radio's PTTP line.** Measure pin 3's **open-circuit voltage** with a DMM, radio on and receiving: expect a pull-up of a few volts. **Do not measure the short-circuit current: shorting pin 3 to ground keys the radio.**
- **The radio's TOT** set to **3 min** (Transmit set mode → Time-out timer).

## 5. Alternatives considered

| Option | Port opened by anything | Boot / plug-in | Crash while keyed | Other cost |
|---|---|---|---|---|
| **RTS ∧ ¬DTR gate (chosen)** | ✅ no key | ✅ | ✅ unkeys (kernel releases both lines) | 2 transistors, no EEPROM change |
| Plain RTS, inverted ("asserted = TX") | ❌ keys while the other program holds the port | ✅ | ✅ | Dire Wolf §7.1: "not recommended" |
| Plain RTS, direct NPN ("high = TX") | ✅ | ❌ keys whenever the port is closed | ❌ | unacceptable |
| FT232R CBUS2 (TXDEN pad) as GPIO | ✅ the tty code never touches CBUS | ✅ inputs at reset; pull-down = off | ❌ **stays keyed**: `ftdi_sio` has no line-release handler, so a pin left high stays high | EEPROM flash (`cbus2=IOMODE`); udev rule for `/dev/gpiochip0`; possible clone-chip quirks. Workable with a charge-pump dead-man |
| Opto (PC817) between DTR and RTS | same as chosen | same | same | ≈ 1 mA output; may need an extra NPN for PTTP's current |
| Audio-tone VOX on Line-Out R | ✅ | ✅ | ✅ | PipeWire could route system sounds to the UCA202; adds a detector and hang time |
| Separate keyer with a firmware watchdog (e.g. ESP32) | ✅ | ✅ | ✅ also covers a hung radio-ctl | Extra device and firmware |
| CI-V TOT as a backstop | — | — | — | Not available on the IC-910H (§2); use the front-panel TOT |

## 6. Software changes for radio-ctl (implemented 2026-11-22)

### 6.1 Serial transport and keyer

Implemented: `internal/transport/ptt.go` (`Serial.SetPTTLine`, `HardwarePTT`), `serial.go` (TIOCEXCL, HUPCL, release on open/close), `internal/rig/ptt.go` (`Config.PTTKeyer`, read-back confirm, `PTTConfirm` default 250 ms), `--ptt` in `cmd/radio-ctl`. The arbiter needed no change: it keys through `Session.SetPTT`, which now uses the keyer. Bench test: `internal/transport/ptt_hw_test.go` (`-tags hardware`, radio disconnected).

| Change | Where |
|---|---|
| Right after every open and **reopen** of the CI-V port: release RTS and DTR (`TIOCMBIC`), make sure `HUPCL` is set (the kernel releases both on close/crash), set `TIOCEXCL` (other non-root opens fail with `EBUSY` while radio-ctl runs) | `internal/transport/serial.go` (`openLocked`, `ConfigureRaw`) |
| `--ptt cat\|rts-dtr` (default `cat`; keeps today's behaviour). `rts-dtr` requires `--allow-transmit` and a serial `--device` | `cmd/radio-ctl` |
| Keyer: **key = `TIOCMBIS(RTS)`** with DTR already released; **unkey = `TIOCMBIC(RTS)`**. Each is a single USB request. Never assert DTR while keyed | `internal/transport` (keyer behind an interface) |
| The TX arbiter keys through the selected keyer. `NoTransmitGuard` / `--allow-transmit` gate the RTS path as well as CI-V. Every key and unkey is confirmed by reading CI-V `1C 00` back; a mismatch unkeys and raises an error | `internal/txarb`, `internal/rig` |
| Shutdown or signal: unkey (release RTS), then close. A crash is covered by `HUPCL` | daemon lifecycle |
| Squelch reader unchanged: it only reads CTS/DSR (`TIOCMGET`/`TIOCMIWAIT`) | `internal/transport/modem.go` |

### 6.2 Operational rules

- **Nothing else may open the CI-V port** while the PTT wire is connected. `TIOCEXCL` enforces this while radio-ctl runs; while it's stopped, the gate still won't key on a normal open (§4.1). Never configure another program for "RTS on, DTR off" (Dire Wolf `PTT … RTS -DTR`, Hamlib `--ptt-type=RTS` with DTR held off).
- Install the ModemManager/udev rule so ModemManager never probes the CI-V port:

```
# /etc/udev/rules.d/99-radio-ctl.rules: IC-910 CI-V cable (FT232R), not a modem
ACTION=="add", SUBSYSTEM=="tty", ATTRS{idVendor}=="0403", ATTRS{idProduct}=="6001", ATTRS{serial}=="A50285BI", ENV{ID_MM_DEVICE_IGNORE}="1"
```

  Then `sudo udevadm control --reload && sudo udevadm trigger`, and re-plug the cable.
- Unit tests use a fake modem-control port only, **never the live radio or a running live daemon**.

## 7. Test plan

### 7.1 Bench, radio disconnected

Scope CH1 on the RTS pad, CH2 on the DTR pad, CH3 on Q2's collector with a **10 kΩ pull-up to 5 V** standing in for the radio's PTTP. Q2's collector must go low **only** in the "TX" rows.

| Step | Expect on CH3 (Q2 collector) |
|---|---|
| USB unplugged → plugged in (enumeration) | high throughout, no pulse |
| Plugged in, nothing running | high |
| `python3 -c 'import serial,time; s=serial.Serial("/dev/ttyUSB0"); time.sleep(5)'` (pyserial asserts both) | high |
| `cat /dev/ttyUSB0` for 5 s, then Ctrl-C | high |
| Manual line control (Python `fcntl` `TIOCMBIS`/`TIOCMBIC`): RTS asserted, DTR released | **low (TX)** |
| Same, then DTR asserted too | high |
| Same TX state, then `kill -9` the process | high within one USB round trip |
| Same TX state, then pull the USB cable | high |
| Host suspend/resume with the port closed | high |
| With C2 = 4.7 µF fitted: a 1 ms RTS pulse | ✅ **stays high** — bench 2026-11-15: PTTP holds 4.90 V, Q2 base bumps only ~0.1 V, no key (the earlier 1 µF build keyed; turn-on ≈ 1.1 ms). See [docs/hardware/ptt-bench/](ptt-bench/README.md) |

Also check the pad levels: released ≈ 5 V, asserted ≈ 0 V. If they are inverted, the EEPROM has `invert_rts`/`invert_dtr` set (§4.3).

### 7.2 Bench, with the radio's PTTP but not transmitting into an antenna

With the radio on and a **dummy load** on both antenna connectors: confirm pin 3 reads its open voltage with the gate idle, and that the radio does not key through any of the §7.1 non-TX steps.

### 7.3 Confirm the theory (operator only, dummy load)

Before relying on the gate, prove that pin-3 keying selects DATA IN. **By hand**, briefly jumper **DATA MAIN pin 3 to pin 2** while a 1 kHz tone plays on Line-Out L (radio-ctl can play the tone on request; it doesn't key). If the second receiver hears the tone, the theory holds. If not, stop and re-check 9600 OFF, mode FM and the TX cable.

### 7.4 On air (operator, dummy load first)

Key through radio-ctl's arbiter with `--ptt rts-dtr`. Confirm the `1C 00` read-back follows each key and unkey. Set deviation with Dire Wolf's `-x` calibration tone and a second receiver. Then send an APRS message to the HT, and check that the unkey releases at the end of every frame.

## 8. Bill of materials (added to the interface)

| Qty | Part |
|---|---|
| 1 | BC557 PNP (TO-92) |
| 1 | BC547 NPN (TO-92) |
| 1 | 1N4001 (any 1N400x rectifier or 1N4148 signal diode) |
| 2 | 47 kΩ |
| 1 | 100 kΩ |
| 1 | 10 kΩ |
| 1 | 1 nF ceramic |
| 1 | 4.7 µF (C2, debounce / glitch filter — bench-tuned up from 1 µF) |
| — | One extra wire in the MAIN mini-DIN lead (pin 3) |

## 9. Doc updates once validated

- [Audio interface doc](ic910-audio-interface.md): the TL;DR "PTT" row, §6 PTT, the §4 "Pins not used" list (pin 3 is now used on MAIN), the BOM and §8 commissioning.
- ADR-0001 §3 / ADR-0002: the keyer is the RTS ∧ ¬DTR gate; CI-V `1C 00` is read-back only.
- [Validation report](validation-2026-10-18.md): add the §7 results.
