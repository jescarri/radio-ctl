# IC-910H audio interface: bench validation report

- **Date:** 2026-10-18
- **Scope of this run:** the complete audio interface **without the radio** (receive cables, transmit cable with its level pad, both squelch buffers through the CI-V cable's FTDI), plus a Direwolf AFSK loopback.
- **Design under test:** [IC-910H ↔ computer audio interface](ic910-audio-interface.md) (rev 3). The earlier protoboard check of one squelch buffer (2026-10-15, [`SDS00001.png`](SDS00001.png)) is described there in §4 *Bench validation*.
- **Captures:** [`validation-2026-10-18/`](validation-2026-10-18/), Siglent scope screenshots copied from the instrument. File names describe the capture; the original scope numbering is listed in [Appendix C](#appendix-c-capture-index).

## Summary

| Area | Result | Notes |
|---|---|---|
| RX MAIN (pin 5 → Line-In L) | **PASS** | 1000 Hz, 279 mV rms, THD 0.09 %, SNR 70 dB, isolation 88 dB |
| RX SUB (pin 5 → Line-In R) | **PASS** | 1500 Hz, 283 mV rms, THD 0.08 %, SNR 71 dB, isolation 90 dB (after re-seating a plug) |
| RX headroom | **PASS** | Clean to 3.6 V p-p (1.27 V rms), ≈ 13 dB above the radio's 300 mV maximum |
| TX pad (10 k / 1 k → pin 1) | **PASS after two fixes** | Found an open ground and the 1 kΩ on the wrong side of the 10 kΩ; reworked, ratio 0.087 (−21 dB) |
| TX full-scale cap | **PASS** | Card at 100 % volume, full-scale tone: 300 mV p-p / 108 mV rms at pin 1, no DC |
| AFSK loopback (Direwolf `atest`) | **PASS** | 10 of 10 packets decoded through the whole chain; level very low at 82 % mixer volume (see §5) |
| Squelch buffers → FTDI | **PASS (live)** | Both lines follow the input with clean edges (±1 ms) and are independent. The generator bench looked inverted, but the live knob test (§4.3) shows radio-ctl's **default polarity is correct**: no `--squelch-invert` |

**Readiness:** the interface is ready for **receive** with `--squelch hardware` (default polarity), once the pre-connection checks in §8 are done. **Transmit** needs the operator-only commissioning steps on a dummy load (§8.3).

## 1. Equipment and setup

| Item | Details |
|---|---|
| Sound card | Behringer UCA202/222 ("USB Audio CODEC", ALSA `hw:CARD=CODEC`), 48 kHz, 16-bit, stereo |
| CI-V cable | DIY FT232R (`FTDI FT232R USB UART`, 0403:6001), `/dev/ttyUSB0` → `/dev/serial/by-id/usb-FTDI_FT232R_USB_UART_A50285BI-if00-port0`; latency timer 16 ms (default) |
| Signal generator | 2-channel, output set to High-Z load |
| Oscilloscope | Siglent, 4-channel (1 channel used for most captures), probes at 1X |
| Host | Ubuntu 25.04; `alsa-utils`, `sox` + `libsox-fmt-alsa`, Direwolf 1.7 (`gen_packets`, `atest`), Python 3 (standard library only) |
| Radio | **Not connected** during any test. The CI-V cable was on USB only (to power the squelch pull-ups) |

Before each audio test I checked that nothing else held the card or the port (`pgrep radio-ctl`, `pgrep direwolf`, `fuser /dev/snd/*`). Nothing was keyed and nothing was sent on the CI-V bus at any point.

### Tools written for this run

- [`scripts/audio-rx-check.py`](../../scripts/audio-rx-check.py) (`make audio-check EXPECT=1000,1500`): records the line-in and reports per channel the tone frequency and level (dBFS and estimated mV), headroom, clipping, DC offset, THD (H2–H5), SNR/SINAD, hum, the strongest spurs, level stability and dropouts in 100 ms blocks, crosstalk from the other channel and L/R mapping. Verdicts are PASS/WARN/FAIL, and the exit status is 0/1/2 (3 = could not record). `--watch` repeats every ~1.5 s for cable wiggling; `--wav` analyses a file; `--json` gives machine-readable output. It only records, never plays.
  - Before trusting it on hardware, I checked it against synthetic WAVs (made with `sox`) of a clean pair, swapped leads, a dead channel, an overdriven input, shorted leads (−20 dB leak), a 300 ms dropout, heavy 60 Hz hum and the same tone on both channels. Each case produced the expected verdict.
  - The analysis is a pure-Python FFT, 8192 points, with a 4-term Blackman-Harris window (−92 dB side lobes) and Welch averaging. A first version with a Hann window under-read the SNR of a clean tone at 49 dB (leakage); Blackman-Harris reads the true ≈ 80 dB floor of 16-bit audio.
- The FTDI line reader in [Appendix B](#appendix-b-ftdi-line-reader): it reads CTS/DSR with `TIOCMGET` on the open port, without changing termios or sending anything.

## 2. Receive path (DATA pin 5 → Line-In)

**Method.** The generator was injected at the **mini-DIN plug end** of each receive cable, between pin 5 (AF OUT) and pin 2 (GND), so the cable wiring is tested as well as the card. Generator CH1 → MAIN cable → Line-In L; CH2 → SUB cable → Line-In R. Different tones on the two channels (1000 Hz and 1500 Hz) make the mapping and crosstalk measurable. Level: 0.85 V p-p ≈ 300 mV rms, the radio's maximum AF OUT (manual p. 13).

### 2.1 Fault-finding (kept for the write-up)

The first recordings did not look right. Each one was analysed and led to the next check:

| # | Setup | L (MAIN) | R (SUB) | Diagnosis |
|---|---|---|---|---|
| 1 | CH1 + CH2 on | noise, −61.5 dBFS; only a −45 dB copy of R's tone | 1 kHz, −16 dBFS | Only one tone in the file. L input looked **floating** (a floating input picks up ~45 dB crosstalk) |
| 2 | CH2 off | unchanged | **unchanged**, 1 kHz | The tone on R was CH1 (MAIN): **MAIN lead in the R jack** |
| 3 | after moving plugs, both at 1 kHz | 1 kHz, −16 dBFS | 1 kHz, −16 dBFS | Phase L−R = −7.5° with no drift = one sample at 48 kHz (the known UCA202 inter-channel delay). It could not show whether one signal was bridged onto both, hence the next step |
| 4–8 | CH2 → 1500 Hz | 1 kHz ✔ | **silent**, −90 dBFS | MAIN fine. The SUB tone was on the RCA plug but did not reach the ADC. The R floor (−90 dBFS) said "terminated", not floating |
| 9 | plugs swapped at the card | silent | 1 kHz ✔ | **The fault followed the SUB lead, not the card.** Both card inputs proved good |
| 10 | plugs re-seated | 1000 Hz ✔ | 1500 Hz ✔ | Fixed: an unseated / wrong-jack RCA plug |

Lessons: use **two different tones** from the start; a channel that is floating reads about −61 dBFS of pickup, while a terminated quiet input reads about −90 dBFS; and swapping the plugs at the card separates card faults from cable faults in one recording.

### 2.2 Final result

`make audio-check` output (operator's run):

```
── L / MAIN ────────────────────────────────────────────────────
  tone           999.98 Hz
  level        -16.1 dBFS  ≈ 279 mV rms / 0.79 V p-p   headroom 13.1 dB
  peak         -13.1 dBFS   clipped samples 0   DC +0.000 %
  THD         0.094 %   (H2 -60.7 dB, H3 -74.8 dB, H4 -85.8 dB, H5 -90.8 dB)
  SNR         70.2 dB   SINAD 60.1 dB   noise -86.3 dBFS
  hum         50 Hz family -85.0 dB rel. tone
  stability   swing 0.00 dB over 37 blocks, dropouts 0
  spurs       9000 Hz -95.7 dBFS, 11000 Hz -96.1 dBFS, 13000 Hz -97.7 dBFS
  crosstalk   -88.3 dB (other channel's tone leaking in)
  [PASS] signal healthy
  [PASS] isolation 88.3 dB

── R / SUB ─────────────────────────────────────────────────────
  tone          1500.00 Hz
  level        -16.0 dBFS  ≈ 283 mV rms / 0.80 V p-p   headroom 13.0 dB
  peak         -13.0 dBFS   clipped samples 0   DC +0.000 %
  THD         0.079 %   (H2 -62.0 dB, H3 -89.0 dB, H4 -94.1 dB, H5 -91.2 dB)
  SNR         70.8 dB   SINAD 61.5 dB   noise -86.8 dBFS
  hum         50 Hz family -82.1 dB rel. tone
  stability   swing 0.00 dB over 37 blocks, dropouts 0
  spurs       19500 Hz -95.6 dBFS, 101 Hz -98.1 dBFS, 13500 Hz -100.7 dBFS
  crosstalk   -90.4 dB (other channel's tone leaking in)
  [PASS] signal healthy
  [PASS] isolation 90.4 dB

OVERALL: PASS
```

- **Isolation 88–90 dB** is better than the card's −77 dB specification, so MAIN and SUB are independent (the whole point of rejecting the Y-splitter, design doc §2).
- The H2 of about −61 dB is the same on both channels, which points to the generator rather than the card. The spurs are high harmonics of the test tones at about −96 dBFS. Hum is negligible, so the grounding is good.

### 2.3 Headroom

SUB was raised in steps while `scripts/audio-rx-check.py --watch` ran:

| Generator | Actual V rms | Script reading (1.26 V FS assumption) | Ratio | Level | THD |
|---|---|---|---|---|---|
| 0.85 V p-p | 0.301 | 0.283 | 1.062 | −16.0 dBFS | 0.08 % |
| 3.05 V p-p | 1.078 | 1.014 | 1.063 | −4.9 dBFS | 0.07 % |
| 3.5 V p-p | 1.237 | 1.165 | 1.062 | −3.7 dBFS | 0.06 % |
| 3.6 V p-p | 1.273 | 1.198 | 1.062 | −3.5 dBFS | 0.06 % |

- Still no clipping at 3.6 V p-p, and the test stopped there. The WARN verdicts at these levels only mean "less than 6 dB of headroom left".
- The constant ratio of 1.062 means the input is linear, and its **real full scale is ≈ 1.34 V rms (≈ 3.8 V p-p)**, 0.5 dB above the 1.26 V datasheet figure (assuming the generator's amplitude is accurate). Use `--fs-vrms 1.34` with the script for volt readings that match the generator.
- **Headroom at the radio's maximum AF OUT (300 mV rms) ≈ 13 dB.** The radio cannot overload this input; set the capture gain so Direwolf shows about 50.

## 3. Transmit cable and level pad (Line-Out L → 10 kΩ / 1 kΩ → DATA pin 1)

The pad is the voltage divider inside the transmit cable: 10 kΩ in series from the RCA tip to pin 1, and 1 kΩ from pin 1 to ground. It divides by 11 (−20.8 dB), so even a runaway software level cannot overdrive DATA IN (design doc §4). In this build the resistors are at the mini-DIN end and the cable is sealed, so every test was made from the two ends.

**Method.** Generator → RCA plug (tip = signal, sleeve = ground), 1 kHz sine, 2.84 V p-p (1.0 V rms). Scope on mini-DIN pin 1, ground clip on pin 2. Expected ≈ 257 mV p-p / ≈ 91 mV rms (≈ 236 mV p-p with a 10 kΩ load standing in for DATA IN).

### 3.1 Fault-finding sequence

| Step | Capture | Observation | Diagnosis |
|---|---|---|---|
| a | [01](validation-2026-10-18/01-tx-generator-2.8mVpp-wrong-units.png), [02](validation-2026-10-18/02-tx-generator-2.8mVpp-1mVdiv.png) | CH1 Ampl ≈ 2.7 mV; Pk-Pk 10–20 mV; counter 120–340 kHz | Generator set to **2.8 mV p-p instead of 2.8 V p-p**. At that level the scope's broadband noise dominates: Pk-Pk and the frequency counter are meaningless, and only *Ampl* tracks the sine |
| b | [03](validation-2026-10-18/03-tx-pin1-ground-open.png) | Pin 1: Ampl 2.84 V, RMS 1.01 V, 1 kHz, the **full input** | No division. **The ground between the RCA sleeve and pin 2 was open**, so the 1 kΩ had no return path. Fixed by the operator |
| c | [04](validation-2026-10-18/04-tx-pin1-1k-across-input.png) | Pin 1: Ampl 2.64 V, RMS 0.945 V | Still undivided, and the generator itself had sagged from 2.84 to 2.64 V. A 50 Ω source dropping that much means something of about 1 kΩ was **loading the input directly** |
| d | DMM | RCA tip ↔ ground **1 kΩ** (should be 11 kΩ); pin 1 ↔ pin 2 **10 kΩ** (should be 1 kΩ) | Confirmed: the **1 kΩ was across the RCA input** and the 10 kΩ ran from there to pin 1 (the 10 kΩ lead was on the wrong node). The circuit was a 1 kΩ load plus a series 10 kΩ, not a divider |
| e | [05](validation-2026-10-18/05-tx-pin1-after-rework.png) | After the rework, pin 1: **RMS 87.75 mV**, 1.00 kHz | ✅ Ratio 0.087 (−21.1 dB), close to the ideal 0.091 (resistor tolerance plus probe and source loading). Pk-Pk read 320 mV only because CH1 was at 500 mV/div: the trace is a staircase of a few ADC codes, so trust RMS at that setting |

Captured topologies, for the write-up:

```
Step b (ground open)             Step c/d (1 k on the wrong side)    Step e (correct)

RCA tip ─[10k]─●─▶ pin 1          RCA tip ─●─[10k]──▶ pin 1          RCA tip ─[10k]─●─▶ pin 1
               │                           │                                        │
             [1k]                        [1k]                                     [1k]
               │                           │                                        │
          pin 2 ╳ RCA sleeve          GND ─●───────── pin 2              GND ───────●── pin 2
     (no return → no division)    (1k loads the source, no division)       (÷11, −20.8 dB)
```

Diagnostic tells worth keeping:
- **The source's own voltage drop.** With a 50 Ω generator, the input should barely move under the pad's 11 kΩ load. A drop of several percent means a low-value resistor sits across the input.
- **Resistances from the ends of a sealed cable** settle the topology: correct is tip ↔ sleeve 11 kΩ, pin 1 ↔ pin 2 1 kΩ, tip ↔ pin 1 10 kΩ.
- **Never test the pad backwards** (generator on pin 1, scope on the tip). The scope then reads about the same voltage at both ends whether the pad is right or wrong.
- The resistors' position along the cable does not matter electrically; their **topology** does.

### 3.2 Card at full scale into the pad (the hardware cap)

The card drove the cable itself: ALSA `PCM` set to 100 % (0 dB) for the test, a 1 kHz sine at −0.1 dBFS on Line-Out L only, for 30 s:

```bash
amixer -c CODEC sset PCM 100%
sox -n -r 48000 -c 2 -b 16 -t alsa hw:CARD=CODEC synth 30 sine 1000 gain -0.1 remix 1 0
amixer -c CODEC sset PCM 105        # restore 82 % (-23 dB)
```

Capture [06](validation-2026-10-18/06-tx-pin1-card-full-scale.png) (07 is the same screen with the "saved" banner):

| | Limit | Measured | |
|---|---|---|---|
| Ampl at pin 1 | ≤ 0.32 V p-p | **300 mV** | ✅ |
| RMS at pin 1 | ≤ ≈ 115 mV | **108 mV** | ✅ |
| Pk-Pk | — | 368 mV | noise spikes on top of the sine (Max 188 mV against Top 152 mV) |
| DC (Mean) | ≈ 0 | **1.66 mV** | ✅ no series capacitor needed |
| Radio cut-off (manual p. 54) | 0.6 V p-p | 0.30 V | ✅ ≈ 2× margin |

- The card's own full-scale output is 108 mV ÷ 0.0877 ≈ **1.23 V rms**, matching its 2 dBV specification.
- **Into the radio**, DATA IN's own load (≈ 10 kΩ) brings the 1 kΩ leg to ≈ 909 Ω, so the worst case becomes ≈ 99 mV rms / 0.28 V p-p. That is right at the 100 mV rms MOD reference: the pad caps the drive exactly where the design intended.

Not done: the 10 kΩ loaded reading (optional) and a check that Line-Out R is silent (skipped at the operator's request; R is unused).

## 4. Squelch buffers → FTDI modem-status inputs

**Circuit** (design doc §4): DATA pin 6 (SQL) → R_B 100 kΩ → BC547 base (R_BE 100 kΩ to ground); collector → R_PU 10 kΩ pull-up and the FT232R input. MAIN → CTS#, SUB → DSR#.

**Method.** The generator stood in for the radio's SQL line on pin 6, against pin 2. The FTDI cable was on USB only (powering the pull-ups) and not connected to the radio. The PC read the lines with the [Appendix B](#appendix-b-ftdi-line-reader) script over 10 s windows.

### 4.1 Sequence

| Run | Generator | Result | Interpretation |
|---|---|---|---|
| 1 | Square, 100 Hz–1 kHz | CTS: 1544 edges in 6 s, asserted 31 % | The line is alive, but a ≥ 100 Hz square is aliased by the FTDI's USB status reporting (latency timer 16 ms) and a ~1 kHz polling loop. The numbers mean nothing at that rate |
| 2 | "1 µHz" | CTS static clear for 10 s | One cycle at 1 µHz lasts 11.6 days, so the line was effectively frozen at one level |
| 3 | 0.5 Hz, 50 % duty | CTS: 10 edges, every **1000 ms ± 1 ms**, asserted 50 % | Clean, glitch-free following. Polarity still unknown with a symmetric wave |
| 4 | 0.5 Hz, **0 ↔ 5.2 V, high 80 %** ([08](validation-2026-10-18/08-sql-drive-0.5Hz-roll-a.png), [09](validation-2026-10-18/09-sql-drive-0.5Hz-roll-b.png), [10](validation-2026-10-18/10-sql-drive-0.5Hz-triggered.png)) → MAIN pin 6 | CTS asserted **400 ms** of every 2 s (20 %), clear 1600 ms | Asserted during the **0 V** phase |
| 5 | same → SUB pin 6 | DSR asserted **400 ms** of every 2 s (20.1 %), clear 1600 ms; CTS static clear | Same result on SUB; MAIN undriven reads clear. No crosstalk between the bands |

The **asymmetric duty-cycle trick** is what settles polarity without synchronising the scope and the PC: with a 20 %/80 % wave, the asserted fraction tells which input level asserts the line.

Captures 08–10 are the **generator output** (the buffer input), showing a 0.5 Hz rectangle from 0 V (Base 0.00–0.08 V) to ≈ 5.2 V (Top), +Duty ≈ 80 %, period 2.00 s. The drive was 5.2 V rather than the radio's 8 V. That is still well above the buffer's switching threshold (≈ 0.65 V × (R_B + R_BE) / R_BE ≈ 1.3 V), but the 6–8 V range itself was not exercised.

### 4.2 Polarity result

| Input (pin 6) | Radio meaning | Design: line / radio-ctl default | **Measured** |
|---|---|---|---|
| High (8 V on the radio; 5.2 V here) | squelch **closed** | asserted → *closed* | **clear** → default would read *open* ❌ |
| 0 V | squelch **open** | clear → *open* | **asserted** → default would read *closed* ❌ |

On the bench, both bands read inverted **relative to the design's assumed SQL sense** (pin 6 = 0 V when open), and identically so. Timing (±1 ms), edge quality (no chatter) and band independence are all good. **§4.3 shows that the live radio resolves this the other way**: the default polarity is correct, so the radio's SQL sense must be the opposite of the assumption.

Open question for a later write-up: which stage does the inversion relative to the doc's truth table? One capture would tell, with CH1 on pin 6 and CH2 on the FTDI CTS/DSR wire (the collector):
- If the collector is **low while the input is high**, the buffers invert as designed, and the inversion is in the **FT232R itself**: its EEPROM has per-signal "invert" options that some cable builders set. The flag is then the correct permanent fix.
- If the collector is **high while the input is high**, the buffers do not invert: the output is taken from the emitter, or the BC547 is fitted backwards (flat face toward you, legs down: C–B–E). Rework it, or keep the flag if the levels are clean.

### 4.3 Live knob test on the IC-910H (decisive)

radio-ctl was first started with `--squelch hardware --squelch-invert`, following the bench result, and polled once a second through `GET /api/v1/audio`. MAIN on 146.940 MHz FM:

| Time | MAIN squelch as read (with `--squelch-invert`) | Gate | MAIN audio at the card |
|---|---|---|---|
| 22:21:08–11 | "open" | open | −86 dBFS (silence) |
| **22:21:12** | **"closed"** | **shut** | **−35 dBFS** (signal; the operator heard the squelch open) |
| 22:21:13–15 | "open" | open | −86 dBFS (silence) |

The audio was present exactly when radio-ctl read "closed": **with the invert flag, the gate muted signals and passed silence.** Removing `--squelch-invert` gives the correct sense. Two conclusions:

1. **This radio's SQL pin is high when the squelch is open**, the opposite of the "0 V open / +8 V closed" assumed in the design doc (§1 table, from the ACC SQLS description). Combined with this cable's buffer and FTDI, the net result matches radio-ctl's default. A DMM reading of pin 6 with the knob open and then closed would confirm it.
2. **This unit's DATA AF OUT goes quiet (≈ −86 dBFS) while the squelch is closed**, despite the manual's *"AF output … is not cut by the squelch circuit"* (p. 52). It still needs checking whether that holds on both bands and in every mode, since Direwolf prefers ungated audio.

**Lesson: a generator bench test can validate timing, levels and independence, but polarity only end-to-end against the real radio**, because it depends on assumptions about the source.

## 5. AFSK loopback through Direwolf

**Wiring.** Line-Out L → TX cable (pad) → TX mini-DIN pin 1 → clip lead → MAIN RX mini-DIN pin 5 → RX cable → Line-In L; pin 2 ↔ pin 2 for ground. This is the radio's DATA-socket job turned around: pin 1 in, pin 5 out.

```bash
for i in $(seq 1 10); do echo "N0CALL>APRS,WIDE1-1:>radio-ctl loopback test $i of 10"; done > msgs.txt
gen_packets -r 48000 -o clean.wav msgs.txt     # 1200 bd AFSK, no added noise
atest -B 1200 clean.wav                         # baseline: 10 packets decoded
arecord -D hw:CARD=CODEC -f S16_LE -r 48000 -c 2 -d 10 lb.wav &
sox clean.wav -c 2 -t alsa hw:CARD=CODEC remix 1 0   # Line-Out L only, mixer at 82 %
sox lb.wav lbL.wav remix 1 && atest -B 1200 lbL.wav
```

Note: `gen_packets -n N` deliberately adds more noise to each successive packet, so its baseline decodes only 7 of 10. For a pass/fail loopback, generate clean packets from a message file as above.

| | Result |
|---|---|
| Baseline (file) | 10 of 10 |
| **Loopback (L)** | **10 of 10**, payloads identical ("radio-ctl loopback test 1…10 of 10") |
| Recorded level, L | RMS 0.00026 FS (−72 dBFS) ≈ **0.5 mV rms at pin 1**; Direwolf "audio level = 0" |
| Recorded level, R | −83 dBFS floor; no leak from L |

**The low level is the finding.** With the ALSA `PCM` control at its current 82 % ("−23 dB"), pin 1 received only ≈ 0.5 mV rms, against the ≈ 100 mV rms the radio needs for full deviation. That is about 4× (12 dB) below what the nominal −23 dB predicts, so this mixer's dB scale is not trustworthy either. On the air at this setting the radio would send a nearly unmodulated carrier. The decode succeeded only because a wire loop adds no noise.

- **Transmit setting:** run the card's `PCM` control at or near **100 %**. §3.2 showed that even 100 % plus a full-scale signal is capped at ≈ 100 mV rms at DATA IN. Then set the deviation on air with Direwolf's `-x` calibration tone and a second receiver (§8.3).
- **Receive is unaffected.** On the air, the receive level comes from the radio's AF OUT (100–300 mV), which §2 measured at about −16 dBFS.

## 6. Software changes made alongside (branch `implement_hardware_sql`)

| Change | Where |
|---|---|
| `--squelch hardware` (aliases `ftdi`, `hw`); unknown values rejected at start-up (exit 2) instead of silently falling back to software; `--squelch hardware` with `--fake-rig` rejected | `internal/audio/hub.go` (`ParseSquelch`), `cmd/radio-ctl/audio.go` |
| Per-band polarity: `--squelch-invert` (both), `--squelch-invert-main`, `--squelch-invert-sub` | `internal/transport/modem.go` (`SquelchLines.InvertMain/InvertSub`) |
| `--ftdi-latency N`: sets the FTDI latency timer through sysfs (resolves `/dev/serial/by-id`) | `transport.SetLatencyTimer` |
| Commissioning log: `squelch: FTDI lines main_open=… sub_open=… cts=… dsr=…` (Info once at start, Debug on every change) | `cmd/radio-ctl/audio.go` |
| UI shows the source as "hardware (radio SQL lines)" | `ui/src/components/audio/AudioBar.svelte` |
| Bench tool `scripts/audio-rx-check.py`, `make audio-check` | this run |

Tests: `go test ./...` passes; `-race` passes on audio, transport and cmd; `svelte-check` reports 0 errors.

## 7. What was *not* validated

| Item | Why it matters | When |
|---|---|---|
| **Pin identity against the radio's socket**, especially **pin 3 (PTTP) isolation** on all three plugs | Pin 3 grounded = the radio transmits. A mirrored pin map could land the 1 kΩ (TX cable) or the 200 kΩ of R_B + R_BE (squelch inputs) on pin 3 | **Before connecting** (§8.1) |
| Squelch: pin 6 voltage vs knob on the real radio (confirms the reversed SQL sense, §4.3); collector levels with the pull-up powered; the pull-up supply voltage and the FT232R's VCCIO | A pull-up to 5 V on a 3.3 V-VCCIO board over-drives the FTDI input | DMM, soon |
| Squelch at the radio's real 6–8 V levels (tested at 5.2 V) | Base current ≈ 70 µA at 8 V must stay within the radio's 100 µA SQL rating | With the radio (§8.2) |
| Real SQL voltage (≈ 8 V closed / 0 V open) | Confirms the radio side of the buffer | With the radio (§8.2) |
| TX deviation, CAT PTT keying DATA IN, satellite-mode uplink | On-air behaviour | Operator, dummy load (§8.3) |
| `--ftdi-latency 1` on the real port | Needs root or a udev rule | Optional |

## 8. Readiness checklist for connecting the IC-910H

### 8.1 Before plugging anything into the radio (bench, DMM)

1. **Pin 3 (PTTP) isolation.** On the MAIN plug (TX + RX + SQL) and the SUB plug (RX + SQL), pin 3 must be **open to every other pin**, measured from the plug face. If pin 3 reads 1 kΩ, 100 kΩ, 200 kΩ or anything but open, **stop**: the pin map is mirrored.
2. **TX cable from the plug face:** pin 1 ↔ pin 2 ≈ **1 kΩ**; RCA tip ↔ pin 1 ≈ **10 kΩ**; RCA tip ↔ sleeve ≈ **11 kΩ**.
3. **RX cables:** pin 5 → their RCA tip and pin 2 → sleeve, each by continuity (already proven functionally in §2).
4. **Squelch inputs:** pin 6 ↔ pin 2 ≈ **200 kΩ** (R_B + R_BE, BC547 off) on each plug.
5. **FTDI board:** measure VCCIO and the R_PU supply. If VCCIO is 3.3 V, the pull-ups must go to 3.3 V, not 5 V.
6. ~~Squelch root cause~~: settled by the live test (§4.3). The default polarity is correct.

### 8.2 Connect for receive only

Radio set-up (design doc §8): set mode **"9600" = OFF**; front microphone unplugged for data work.

1. **Measure SQL on pin 6 with a DMM before connecting the buffer** (design doc §8 step 2): ≈ 8 V closed, ≈ 0 V open.
2. Start radio-ctl **without** `--allow-transmit` (it refuses every PTT):
   ```bash
   bin/radio-ctl --device /dev/serial/by-id/usb-FTDI_FT232R_USB_UART_A50285BI-if00-port0 \
     --audio-capture hw:CARD=CODEC --squelch hardware --log-level debug
   ```
3. Open and close each band's squelch with the knob. Watch the `squelch: FTDI lines` log and the UI's gate indicator: **MAIN must follow MAIN's knob and SUB SUB's**, with open = signal present. (Done for MAIN on 2026-10-18, §4.3. SUB is still to do. Its −87 dBFS at the time was read as "open" under the wrong invert flag, so it was really a closed squelch with the AF output silent, not a wiring fault.)
4. `make audio-check` with both bands on 144.390 MHz: levels around −20…−15 dBFS, no clipping.
5. Run the APRS profile and confirm Direwolf decodes on channel 0 (MAIN) and channel 1 (SUB).

### 8.3 Transmit commissioning (operator only, **dummy load**)

These steps key the transmitter, so the operator does them by hand. Automated tests never key the live rig.

1. Raise ALSA `PCM` to ≈ 100 % (§5). The pad caps DATA IN at ≈ 100 mV rms.
2. With `--allow-transmit`, key via CAT PTT through radio-ctl's arbiter. Check the AFSK (Direwolf `-x` tone) and voice on a second receiver, then set deviation.
3. Satellite mode: prove that MAIN pin 1 modulates the SUB-band uplink (design doc §8 step 3.3).

## Appendix A: Reproducing the receive measurements

```bash
sudo apt install sox libsox-fmt-alsa
make audio-check EXPECT=1000,1500              # generator: CH1 1 kHz → MAIN, CH2 1.5 kHz → SUB, 0.85 V p-p
scripts/audio-rx-check.py --watch              # headroom sweep / cable wiggling
scripts/audio-rx-check.py --fs-vrms 1.34       # volt readings calibrated to this card
```

## Appendix B: FTDI line reader

Reads CTS/DSR for 10 s and prints the edges and the asserted duty. It does not change the port settings and does not transmit. Run it only with the CI-V cable disconnected from the radio, or with radio-ctl stopped.

```python
import os, fcntl, struct, termios, time
fd = os.open("/dev/ttyUSB0", os.O_RDONLY | os.O_NOCTTY | os.O_NONBLOCK)
def lines():
    b = struct.unpack("I", fcntl.ioctl(fd, termios.TIOCMGET, struct.pack("I", 0)))[0]
    return bool(b & termios.TIOCM_CTS), bool(b & termios.TIOCM_DSR)
dur, n, on, prev, edges = 10.0, 0, [0, 0], lines(), [[], []]
t0 = time.monotonic()
while (t := time.monotonic() - t0) < dur:
    cur = lines(); n += 1
    for i in (0, 1):
        on[i] += cur[i]
        if cur[i] != prev[i]:
            edges[i].append((round(t, 3), cur[i]))
    prev = cur
    time.sleep(0.001)
for i, name in ((0, "CTS (MAIN)"), (1, "DSR (SUB)")):
    print(f"{name}: {len(edges[i])} edges, asserted {100 * on[i] / n:.1f}%", edges[i][:6])
```

Drive pin 6 with a **0.5 Hz, 20 %/80 % rectangle from 0 V to a high level**. The asserted fraction then gives the polarity directly; a fast square wave aliases.

## Appendix C: Capture index

| File | Scope file | Shows |
|---|---|---|
| [01-tx-generator-2.8mVpp-wrong-units.png](validation-2026-10-18/01-tx-generator-2.8mVpp-wrong-units.png) | SDS00001 | Generator at 2.8 **m**V p-p (unit error); noise dominates Pk-Pk and the counter |
| [02-tx-generator-2.8mVpp-1mVdiv.png](validation-2026-10-18/02-tx-generator-2.8mVpp-1mVdiv.png) | SDS00002 | Same, at 1 mV/div |
| [03-tx-pin1-ground-open.png](validation-2026-10-18/03-tx-pin1-ground-open.png) | SDS00003 | Pin 1 = full input (2.84 V, 1.01 V rms): ground open |
| [04-tx-pin1-1k-across-input.png](validation-2026-10-18/04-tx-pin1-1k-across-input.png) | SDS00004 | Pin 1 = 2.64 V after the ground fix: 1 kΩ across the input |
| [05-tx-pin1-after-rework.png](validation-2026-10-18/05-tx-pin1-after-rework.png) | SDS00005 | Pin 1 = 87.75 mV rms after the rework: pad correct |
| [06-tx-pin1-card-full-scale.png](validation-2026-10-18/06-tx-pin1-card-full-scale.png) | SDS00006 | Card at 100 % / full scale: 300 mV p-p, 108 mV rms at pin 1 |
| [07-tx-pin1-card-full-scale-saved.png](validation-2026-10-18/07-tx-pin1-card-full-scale-saved.png) | SDS00007 | Same measurement ("saved" banner) |
| [08-sql-drive-0.5Hz-roll-a.png](validation-2026-10-18/08-sql-drive-0.5Hz-roll-a.png) | SDS00008 | Squelch drive (generator): 0.5 Hz, 0 → 5.2 V, +Duty 80 %, roll mode |
| [09-sql-drive-0.5Hz-roll-b.png](validation-2026-10-18/09-sql-drive-0.5Hz-roll-b.png) | SDS00009 | Same, a later frame |
| [10-sql-drive-0.5Hz-triggered.png](validation-2026-10-18/10-sql-drive-0.5Hz-triggered.png) | SDS00010 | Same, triggered |
