# IC-910H ↔ computer audio interface — connectivity proposal

Status: **Proposed** · rev 3, 2026-10-15 (squelch buffer bench-validated; software implementation spec'd)
Related: [ADR-0001 Direwolf integration](../adr/0001-direwolf-integration.md),
[ADR-0002 Audio streaming](../adr/0002-audio-streaming-webrtc.md)

## TL;DR

| Decision | Choice |
|---|---|
| Scope | **1200 bps AFSK** (APRS, AX.25 packet, ARISS/FM digipeater satellites) and **voice** (repeaters, FM/SSB satellites). **9600 bps is out of scope for now** (§9). |
| Sound card | **Behringer UCA202 or UCA222**. They are the same hardware; buy whichever is in stock. Keep the Syba as a spare. |
| RX audio | **MAIN DATA pin 5 → Line-In LEFT**, **SUB DATA pin 5 → Line-In RIGHT**. Direct connection, no resistors, **no summing**. |
| TX audio (data + voice) | Line-Out LEFT → **10 kΩ / 1 kΩ pad** → MAIN DATA pin 1 (DATA IN). |
| PTT | ~~CAT (CI-V `1C 00 01`) through radio-ctl.~~ **Superseded (2026-10-18):** CI-V keys the carrier but the radio ignores DATA IN. Key by grounding DATA MAIN pin 3 through an RTS ∧ ¬DTR transistor gate; see [PTT correction](ic910-ptt-correction.md). |
| Squelch | **Pin 6 (SQL) of each DATA socket → NPN buffer → the CI-V cable's FT232R inputs: MAIN → CTS#, SUB → DSR#.** This gives real per-band squelch with no CI-V traffic. It gates the browser stream outside satellite mode. (CI-V `15 01` only reports the selected band.) **In satellite mode the gate is bypassed and audio is always open.** |
| Wires to solder | **MAIN: 4 (pins 1, 2, 5, 6)** · **SUB: 3 (pins 2, 5, 6)** + two NPN buffers to the FTDI board |
| Radio setting | Front-panel set mode **"9600" = OFF** (1200 mode) — required for voice and AFSK through DATA IN. |

The Y-splitter / resistor-summing of both DATA sockets into the Syba's mono mic input is **rejected** (§2).

## 1. What the radio provides (IC-910H manual, pp. 12–13, 52–54)

Source: [ICOM IC-910H instruction manual (icomjapan.com)](https://www.icomjapan.com/api/download.php?post_id=2282&fl=JTJGdXBsb2FkcyUyRnN1cHBvcnQlMkZtYW51YWwlMkZjb21tb24lMkZJQy05MTBIXzlhLnBkZg==)
(mirror: [Icom UK PDF](https://icomuk.co.uk/files/icom/PDF/productManual/IC-910H_instruction_v6.pdf), [ManualsLib p.56](https://manualslib.com/manual/514338/Icom-Ic-910h.html?page=56)).

The rear panel has two 6-pin mini-DIN sockets. Manual p. 12: *"Independent data sockets enable simultaneous reception in both MAIN and SUB bands for data communication. (MAIN band: TX/RX, SUB band: RX only)"*.

| Pin | DATA (MAIN) | DATA (SUB) | Used here |
|---|---|---|---|
| 1 | **DATA IN**, TX audio | NC | MAIN ✔ |
| 2 | GND | GND | MAIN ✔ SUB ✔ |
| 3 | PTTP: transmits when grounded | NC | ✘ (insulate) |
| 4 | DATA OUT, 9600 bps discriminator | DATA OUT | ✘ (deferred) |
| 5 | **AF OUT**, 1200 bps / general RX audio | AF OUT | MAIN ✔ SUB ✔ |
| 6 | SQL: 0 V squelch open, +8 V closed | SQL | MAIN ✔ SUB ✔ (to FTDI via NPN) |

Facts that drive the design:

1. **The SUB socket is receive-only.** All TX audio goes into DATA (MAIN) (pp. 12–13).
2. **AF OUT is fixed-level and never squelched.** Manual: *"AF output from the transceiver is continuous and is not cut by the squelch circuit"* (p. 52). It is also independent of the [AF] knob.
3. **1200 bps works in FM or SSB** (p. 52–53). This covers FM packet/APRS and SSB-AFSK.
4. **Satellite mode receives on MAIN and transmits on SUB** (pp. 9, 48). The downlink comes out of DATA (MAIN). The TX input is still DATA (MAIN) pin 1, because the SUB socket has no TX pins.
5. **The front mic stays live** when the radio is keyed. Unplug it for data work (p. 53).
6. **Levels.** The manual gives ACC(1) levels for the same detector and modulator: AF out 100–300 mV rms @ 4.7 kΩ, MOD in 100 mV rms @ 10 kΩ (p. 13). It gives no separate figure for the DATA socket, so we assume the same levels. **Measure once** to confirm.

## 2. Why not the Y-splitter into the Syba

The Syba SD-CM-UAUD (C-Media CM119) has **stereo output but a mono mic input**
([Syba manual PDF](https://www.sybausa.com/wp-content/uploads/download/SD-CM-UAUD%20Manual%20v2.0.pdf),
[Provantage: "Add Stereo Output Mono Input"](https://www.provantage.com/syba-multimedia-sd-cm-uaud~7SYBB01H.htm)). Summing MAIN and SUB into that input fails for four reasons:

1. **Noise summing.** AF OUT is never squelched (fact 2), so the idle band's full FM hiss is always added to the band carrying the signal.
2. **Direwolf can't separate the bands.** It runs one radio channel per audio channel (`ACHANNELS 2` gives left and right, see the [Direwolf User Guide](https://github.com/wb2osz/direwolf/blob/master/doc/User-Guide.pdf)). A mono sum means you can't tell which band heard a packet.
3. **No per-band voice.** You can't hear only the satellite downlink, or mute the APRS band while on a repeater.
4. **Wrong input type.** The mic jack puts electret bias (about 5 V) on the line and has a high-gain preamp. Each band would need a DC-block capacitor and a 10:1 pad.

**Syba-only fallback (MAIN band only):** MAIN pin 5 → 1 µF film cap → 10 kΩ series / 1 kΩ shunt pad → Syba mic tip. For TX, Syba headphone out → the same 10 kΩ/1 kΩ pad → MAIN pin 1. This gives one band of APRS and voice.

## 3. Sound card: Behringer UCA202 / UCA222

The two models are the same hardware. Behringer says they are functionally identical (same specs and chipset). Differences are the case colour, the bundled software and a chip revision: older UCA202 units delay one channel by one sample. That doesn't matter here, because L and R carry independent radios
([Larry Talks Tech: UCA202/UCA222 on Linux](https://larrytalkstech.com/behringer-uca202-uca222-usb-audio-interface-linux/),
[tapeheads.net comparison](https://www.tapeheads.net/threads/behringer-uca202-vs-uca222.80442/),
[Linux notes](https://jamie.lentin.co.uk/peripherals/behringer-uca-222/)).

[UCA222 spec sheet (PDF)](https://www.markertek.com/Attachments/Specifications/Behringer/UCA222-Specifications.pdf) ·
[UCA222 at Sweetwater](https://www.sweetwater.com/store/detail/UCA222--behringer-u-control-uca222-usb-audio-interface)

| Spec | Value | Why it fits |
|---|---|---|
| Line in | RCA stereo, ≈27 kΩ, **max 2 dBV (1.26 V rms)** | AF OUT (100–300 mV rms) connects **directly** with 12–22 dB of headroom |
| Line out | RCA stereo, ≈400 Ω, max 2 dBV | Drives the TX pad cleanly |
| Response | 10 Hz – 22 kHz ±1 dB @ 48 kHz | Far wider than the 300–3000 Hz audio we need |
| Crosstalk | −77 dB @ 1 kHz | MAIN and SUB stay independent |
| Driver | USB Audio Class, 16-bit, 48 kHz | Standard Linux `snd-usb-audio`, nothing to install |

Other options considered: two Syba dongles (works, but needs pads and DC blocks on both inputs and has two clocks), a [Digirig Mobile](https://digirig.net/product/digirig-mobile/) or [AIOC](https://github.com/skuep/AIOC) (single band only).

## 4. Wiring

There are three independent paths. Each one has a signal wire and a ground. Signal flows **left to right** in every drawing.

### Path A: MAIN receive (radio → card), direct, no parts

```
 IC-910H DATA (MAIN)                              UCA202/222
 pin 5 AF OUT   (source) ──────────────────────▶ LINE IN L, RCA tip
 pin 2 GND               ─────────────────────── LINE IN L, RCA sleeve
```

### Path B: SUB receive (radio → card), direct, no parts

```
 IC-910H DATA (SUB)                               UCA202/222
 pin 5 AF OUT   (source) ──────────────────────▶ LINE IN R, RCA tip
 pin 2 GND               ─────────────────────── LINE IN R, RCA sleeve
```

### Path C: transmit (card → radio), through the voltage divider

The divider sits **between the card and the radio**. Its input is the card's line out, and its output (the middle junction) goes to DATA IN.

```
   SIGNAL IN                                               SIGNAL OUT
   UCA202/222 LINE OUT L                                   IC-910H DATA (MAIN)
   (up to 1.26 V rms)                                      (max 115 mV rms)

   RCA tip ────────[ R_TOP 10 kΩ ]────────●────────────▶  pin 1 DATA IN
                                          │
                                          │  junction = divider output
                                          │
                                  [ R_BOTTOM 1 kΩ ]
                                          │
   RCA sleeve ────────────────────────────●──────────────  pin 2 GND
                                       (common ground)
```

- **R_TOP (10 kΩ)** is in series. One end goes to the card's line-out **tip**, the other to the junction.
- **R_BOTTOM (1 kΩ)** is the shunt. One end goes to the junction, the other to **ground**.
- **The junction** connects to radio **pin 1**.
- **Ground** is one continuous wire: RCA sleeve, the bottom of R_BOTTOM, and radio pin 2.
- Vout = Vin × R_BOTTOM / (R_TOP + R_BOTTOM) = Vin × 1/11.

A common mistake is swapping the resistors. With 1 kΩ on top and 10 kΩ to ground, the output is about 91 % of the input, roughly 1.1 V rms, which overdrives DATA IN. A quick check: the **small resistor always goes to ground**.

Build it at the radio end of the cable (inside the mini-DIN shell or a small box near it). The low-level signal then only travels a few centimetres.

### Pins not used

- MAIN: pins 3 and 4. SUB: pins 1, 3 and 4.
- Cut back each unused wire and insulate it on its own.
- LINE OUT R: unused (reserved for the MIC voice fallback, §8).
- CI-V (REMOTE jack): stays on its existing USB cable to radio-ctl, which handles PTT via CAT.

- **Insulate pin 3 (PTTP) carefully.** If it touches pin 2, the radio transmits.
- **Check the pinout with a meter before soldering.** The manual numbers the pins as seen looking at the rear-panel socket. A plug seen from its solder side is mirrored, so confirm each pin by continuity.
- **Shields:** connect the cable shield to pin 2 at the **radio end only**.

### TX pad (R_TOP/R_BOTTOM): a hardware cap on the drive level

Divider ratio: 1 k / (10 k + 1 k) = **0.091 (−20.8 dB)**.

- At the card's full scale (1.26 V rms), DATA IN sees at most **115 mV rms ≈ 0.32 V p-p**.
- That is about the ACC MOD reference level (100 mV rms) and below the 0.6 V p-p where the radio cancels transmission (p. 54). **A runaway software level can't overdrive the radio.**
- Set the ALSA playback level for clean deviation. Use Direwolf's `-x` calibration tone for AFSK. For voice, listen on a second receiver.
- R_TOP/R_BOTTOM: ¼ W 1 % metal film. If the line out ever shows DC, add a 4.7 µF non-polar cap in series with R_TOP (between the RCA tip and R_TOP).

### RX needs no resistors

100–300 mV rms into a 27 kΩ input rated up to 1.26 V rms: no clipping and negligible loading. Set the capture gain so Direwolf shows an audio level around 50
([User Guide, "Adjust audio levels"](https://github.com/wb2osz/direwolf/blob/master/doc/User-Guide.pdf)).

### Unsquelched audio → software squelch

AF OUT carries hiss when no one is talking, so the browser tracks need a gate. Direwolf always gets the ungated audio, which is what it prefers.

**`15 01` is not per band.** The IC-910H CI-V table (manual p. 79) lists `15 01` as *"Read squelch condition (open or closed)"*, with no band argument. It reports the **currently selected band**, which is chosen with `07 D0` (MAIN) or `07 D1` (SUB). Reading both bands would take `07 D1 → 15 01 → 07 D0` on every poll. That toggles the radio's selected band about 10 times a second, moves the front-panel knob focus, and loads the 19200-baud CI-V bus. It also breaks if the operator has SUB selected, because then "MAIN" readings are really SUB. **Rejected.**

**Decision: hardware per-band squelch through the CI-V cable's FTDI modem-status inputs.** A software noise squelch is the fallback.

The CI-V cable is a DIY FTDI build ([DK9JC IC-2730 USB interface](https://www.dk9jc.de/blog/equipment/210-icom-ic-2730-diy-usb-pc-programming-interface-ftdi), based on [N0DIM's OPC-478U clone](http://n0dim.com/Documents/Build-a-OPC-478U-Clone-200727.pdf)). On this host it enumerates as `FTDI FT232R USB UART` (0403:6001, `ftdi_sio`). The FT232R has **four modem-status inputs**: CTS#, DSR#, DCD# and RI#. Linux reads them with `TIOCMGET` and can wait on changes with `TIOCMIWAIT` ([tty_ioctl(4)](https://man7.org/linux/man-pages/man4/tty_ioctl.4.html), [TIOCMGET(2const)](https://man7.org/linux/man-pages/man2/TIOCMGET.2const.html)). **RTS# and DTR# are outputs** and cannot read anything.

- **MAIN SQL (DATA MAIN pin 6) → CTS#**. CTS# is usually on the breakout's header.
- **SUB SQL (DATA SUB pin 6) → DSR#** (FT232RL SSOP pin 9), or DCD# (pin 10). Mini breakouts often expose only DTR/RX/TX/VCC/CTS/GND. If so, solder a thin wire to the chip pin, or to the board pad if there is one. Check the pin numbers against the [FT232R datasheet](https://ftdichip.com/wp-content/uploads/2020/08/DS_FT232R.pdf).

**Why a transistor buffer is needed.** SQL is 0 V when the squelch is open and +8 V when closed. The radio specs the equivalent ACC SQLS line as weak: *"more than 6.0 V / 100 µA"* when closed (manual p. 13). That is too high to feed a 3.3 V FTDI input directly and too weak to drive an opto LED. **One identical NPN buffer per band** shifts the level and inverts it, drawing about 75 µA from SQL.

**Build two copies of this circuit** — one for MAIN, one for SUB. They are wired the same way; only the two endpoints differ (see the table below). Each copy has its own three resistors and its own BC547.

#### The circuit (one band shown)

Signal enters at the left (radio DATA socket) and leaves at the top-right (FTDI input). There are exactly **three nodes**, marked `●`:

```
                                       FTDI VCC (3.3 V)
                                             │
                                       [ R_PU 10 kΩ ]
                                             │
                        COLLECTOR node ──────●───────────▶  FTDI input
                                             │               (CTS# for MAIN,
                                           C │                DSR# for SUB)
   DATA pin 6  ──[ R_B 100 kΩ ]── BASE ──●── B ( BC547 )
   (SQL: 0/+8 V)                  node    │        E
                                          │        │
                                  [ R_BE 100 kΩ ]  │
                                          │        │
   DATA pin 2  ───────────────────────────●────────●────────▶  FTDI GND
   (GND)                            GROUND rail
```

#### What connects to what

| Wire | From (radio end) | To (FTDI / parts end) |
|---|---|---|
| SQL in | DATA pin 6 (SQL) | one end of **R_B** |
| BASE node | R_B other end | transistor **Base** + top of **R_BE** |
| COLLECTOR node | transistor **Collector** | bottom of **R_PU** + the **FTDI input** (CTS# or DSR#) |
| VCC | top of **R_PU** | **FTDI VCC (3.3 V)** |
| **GROUND rail** | DATA pin 2 (GND) | transistor **Emitter** + bottom of **R_BE** + **FTDI GND** |

#### Where the grounds are (the part that trips people up)

There is **one single ground rail** for each buffer. Four things land on it, and they are all the same node:

1. **DATA pin 2** (the radio's DATA-socket ground),
2. the transistor's **Emitter**,
3. the **bottom of R_BE**,
4. **FTDI GND** (the ground of the CI-V/FTDI board).

Tie all four together. **No separate ground wire is needed between the radio and the FTDI board for the squelch signal** — the radio's DATA ground and the CI-V board's ground are already the same chassis ground (they share the rig), so bonding them at the buffer closes the loop. Run one ground wire from DATA pin 2 to the buffer's ground rail, and one from that rail to FTDI GND.

> **MAIN and SUB each have their own DATA pin 2.** Use MAIN's pin 2 as the ground for the MAIN buffer and SUB's pin 2 for the SUB buffer; both still end at the common FTDI GND. Because everything is one chassis ground, you may instead run a single ground back to FTDI GND if that is tidier — electrically it is the same node.

BC547 TO-92 pinout: **flat face toward you, legs down: C – B – E** (left to right). So the left leg is the Collector (→ COLLECTOR node), the middle is the Base (→ BASE node), the right is the Emitter (→ GROUND rail).

| Squelch | SQL pin 6 | Transistor | FTDI pin | Linux `TIOCM_CTS`/`TIOCM_DSR` |
|---|---|---|---|---|
| **Closed** (no signal) | +8 V | on | low | **set** |
| **Open** (signal) | 0 V | off | high (pull-up) | **clear** |

**Two inversions, one result.** The signal flips polarity twice on the way to software, and both flips are intended:

1. The radio's SQL is already "backwards" — **0 V = open** (signal present), **+8 V = closed** (quiet).
2. The common-emitter stage inverts again — base high → collector low.

Net: **a present signal pulls the FTDI input HIGH**, which the FT232R / `ftdi_sio` driver reports as `TIOCM_CTS` (or `TIOCM_DSR`) **clear**. So the software predicate is `squelchOpen := bits & unix.TIOCM_CTS == 0` for MAIN and `bits & unix.TIOCM_DSR == 0` for SUB. The `invert` flag (below) exists because a given FTDI clone can report the opposite TTL sense; the bench run sets the default.

- The radio's DATA ground and CI-V ground are the same chassis ground, so no isolation is needed.
- **Transistor: BC547** (NPN, 45 V, 100 mA, hFE ≥ 110). BC548/549/550 also work. Don't use the BC517: it's a Darlington, its ≈ 0.8–1 V saturation voltage is too close to the FTDI logic-low limit. BC337 works but is oversized. BC327/556/557/558 are PNP and don't fit this circuit.
- **Resistors per band:**
  - **R_B 100 kΩ** (base series). Base current = (8 − 0.65) / 100 k ≈ 70 µA, inside the radio's 100 µA SQL rating. Even if SQL sags to the 6 V spec minimum, base current stays around 50 µA.
  - **R_BE 100 kΩ** (base to emitter). Holds the transistor off when the cable is unplugged and adds noise immunity. Optionally add 1 nF across it as well, for RF immunity near a 100 W rig.
  - **R_PU 10 kΩ** (collector pull-up to FTDI VCC). Collector current = 3.3 V / 10 k ≈ 0.33 mA. That needs hFE ≥ 5, against the BC547's minimum of 110, so the transistor saturates hard (≈ 0.1 V, a clean logic low).
#### Software implementation (`internal/transport` + `internal/rig`)

The reader rides on the CI-V port that `transport.Serial` already holds open (`internal/transport/serial.go`). `golang.org/x/sys/unix` is already a dependency there (`ConfigureRaw` uses it), so no new imports at the module level.

1. **Read the lines — no CI-V traffic, no RTS/DTR writes.** Add a method on `Serial` that reads its fd:

   ```go
   // ModemStatus reports (mainOpen, subOpen). Caller holds no CI-V transaction.
   func (s *Serial) ModemStatus() (bool, bool, error) {
       bits, err := unix.IoctlGetInt(s.fd(), unix.TIOCMGET) // fd from the open Link
       if err != nil { return false, false, err }
       main := bits&unix.TIOCM_CTS == 0 // HIGH pin => signal present (see "two inversions")
       sub  := bits&unix.TIOCM_DSR == 0
       if s.InvertMain { main = !main }
       if s.InvertSub  { sub  = !sub  }
       return main, sub, nil
   }
   ```

2. **Block on edges, don't busy-poll.** A goroutine sleeps inside `TIOCMIWAIT` and only calls `TIOCMGET` when it returns:

   ```go
   // wait for a change on either line (returns when CTS or DSR flips)
   _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd),
       uintptr(unix.TIOCMIWAIT), uintptr(unix.TIOCM_CTS|unix.TIOCM_DSR))
   ```

   Fall back to a 10 ms `TIOCMGET` poll where `TIOCMIWAIT` is unsupported. Either way, debounce: only publish when a band's boolean actually changes.

3. **Polarity.** The predicate is `bits & TIOCM_CTS == 0` (MAIN) / `bits & TIOCM_DSR == 0` (SUB), per the truth table above. `InvertMain` / `InvertSub` config flags flip each band independently; their defaults come from the bench run (§8).

4. **Publish per band on the existing bus** (`internal/rig/bus.go` — `EventDCD` is already the `"squelch"` kind):

   ```go
   bus.Publish(rig.Event{Kind: rig.EventDCD, VFO: "MAIN", On: ptrB(mainOpen), Source: "radio"})
   ```

   The WS layer already forwards `squelch` events; the WebRTC per-band gate (ADR-0002 §1) subscribes and opens/closes each track, **bypassed in satellite mode**.

5. **Stay independent of CAT.** This path shares only the fd with the CI-V link — it must never call `Transceive` and must not reuse `GetDCD`/`15 01`, which reports only the *selected* band (manual p. 79).

6. **Selecting it.** `--squelch hardware` (alias `ftdi`) uses these lines; `--squelch software` (the default) uses the hiss detector; `--squelch off` leaves both gates open. Polarity: `--squelch-invert` flips both lines, `--squelch-invert-main` / `--squelch-invert-sub` flip one. On start radio-ctl logs `squelch: FTDI lines main_open=… sub_open=… cts=… dsr=…` once at Info (every change at `--log-level debug`) for the §8 bench check. `--squelch hardware` with `--fake-rig` is rejected (no FTDI port).

7. **Latency.** The FT232R reports a modem-status change within its USB latency timer (16 ms default). Drop it to 1 ms via `/sys/bus/usb-serial/devices/ttyUSB0/latency_timer` for snappier gating; this also speeds up CI-V replies. `--ftdi-latency 1` does this at start (it resolves `/dev/serial/by-id` links) but needs write access to sysfs; otherwise it warns and carries on. A udev rule avoids running as root: `ACTION=="add", SUBSYSTEM=="usb-serial", DRIVER=="ftdi_sio", ATTR{latency_timer}="1"`.

- **Fallback, if the FTDI inputs can't be wired:** a software noise squelch on the captured audio. It measures hiss energy at about 2.5–3.5 kHz per band, with hysteresis and roughly 300 ms of hang time. FM only; SSB defaults to gate off.

#### Bench validation (2026-10-15)

One buffer was built on a protoboard and driven from a function generator (**≈9 V p-p square, 10 kHz**) into the base, standing in for the SQL line. Scope capture: [`SDS00001.png`](SDS00001.png) — CH1 (yellow) = input at the base, CH2 (magenta) = collector output.

- **Inversion confirmed — and it is correct.** CH2 is 180° out of phase with CH1: input high → output low, input low → output high. That is the common-emitter stage behaving exactly as designed; the collector output is *meant* to invert (this is the second of the two inversions above, and the software predicate already accounts for it). CH1 period 100 µs = 10 kHz, matching the generator.
- **Topology is right.** An emitter-follower would have shown the *same* phase; the inversion proves the output is taken from the collector, not the emitter.
- **Level still to be confirmed with the pull-up powered.** In this capture CH2 swings only ≈88 mV p-p — far below a logic swing. That is consistent with the collector pull-up (R_PU) **not** tied to the FTDI VCC during the test, so the trace is coupling, not the real logic output. With R_PU to a real 3.3 / 5 V rail the collector must swing nearly rail-to-rail (≈0.1 V low, VCC high). Re-measure powered before trusting the line — §8 step 2 checks this.
- **End-to-end polarity** (radio SQL → `TIOCM_CTS`/`TIOCM_DSR` sense) was **not** exercised by this generator test, which covered only the transistor. Confirm it against the live rig per §8 and set the `invert` default from that result.

**Full bench validation without the radio (2026-10-18):** [validation report](validation-2026-10-18.md). Both squelch buffers drive the FTDI lines cleanly (±1 ms, no chatter, bands independent). The generator bench looked inverted against this doc's truth table, but **the live knob test showed radio-ctl's default polarity is correct** (no `--squelch-invert`): this IC-910H's SQL pin appears to be **high when open**, the reverse of the table above, and its DATA AF OUT went silent with the squelch closed. Both still need a DMM confirmation before this doc's tables are changed. The same report covers the RX/TX cable tests and the Direwolf loopback.

**Satellite mode: always open.** In satellite mode the gate is bypassed on both tracks. radio-ctl knows it is in satellite mode from CI-V `1A 07` (answered by this unit) or from an active tracker session. Weak transponder and downlink signals must never be chopped. radio-ctl does **not** change the radio's own SQL setting, because DATA AF OUT ignores it anyway. The UI also offers a per-band "gate off" override.

## 5. Ground loops / RF

- CI-V USB cables are usually **not isolated**, so the radio and computer grounds are already bonded. Start **without** transformers.
- If you hear hum, work through these in order:
  1. Bond the radio GND terminal and the computer to one point.
  2. Add snap-on ferrites on the USB and audio cables.
  3. Only then add 1:1 600 Ω transformers in the audio lines, e.g. [Bourns SM-LP-5001E](https://www.mouser.com/ProductDetail/Bourns/SM-LP-5001E?qs=1dK%2Fvx87kV2hLBpgvZER%2Bg%3D%3D) or [Triad TY-145P](https://www.mouser.com/ProductDetail/Triad-Magnetics/TY-145P/?qs=sGAEpiMZZMv0IfuNuy2LUQkgC9gBe2%2Bkdh0RsLPEKuk%3D). Their 200 Hz–15 kHz response is fine for 1200 AFSK and voice.

## 6. PTT

> **Correction (2026-10-18):** on the live IC-910H, CI-V PTT transmits a carrier **without the DATA IN audio**. The new design keys DATA (MAIN) pin 3 through a two-transistor gate driven by the CI-V cable's RTS and DTR lines (keys only when RTS is asserted and DTR is not): [ic910-ptt-correction.md](ic910-ptt-correction.md). The text below describes the original, superseded plan.

PTT is **CAT only.** radio-ctl owns the CI-V port and every TX is gated by `--allow-transmit`, `NoTransmitGuard` and the TX arbiter (ADR-0002):

- The TNC: Direwolf has no PTT of its own. radio-ctl keys through the arbiter when Direwolf's TX audio arrives (ADR-0001 §3).
- The browser keys through the arbiter.

Pin 3 hardware PTT can be added later if CAT keying ever proves too slow.

## 7. Bill of materials

| Qty | Item | Link | ≈ USD |
|---|---|---|---|
| 1 | Behringer **UCA202** or UCA222 | [UCA222 at Sweetwater](https://www.sweetwater.com/store/detail/UCA222--behringer-u-control-uca222-usb-audio-interface) (UCA202 at any retailer) | 30–40 |
| 2 | 6-pin mini-DIN male lead, open end | [Moonraker open-end lead](https://moonrakeronline.com/us/6-pin-mini-din-data-lead-for-kenwood-and-yaesu-rigs-1-5m-long-to-open-end) · [HamMadeParts](https://hammadeparts.com/shop-for-cables/ols/categories/6-pin-mini-din-tnc-cables) · [Signalink SLCAB6PM](https://www.passion-radio.com/interface-cable/slusb-6pm-1478.html) | 10–15 ea |
| 3 | RCA male plugs or RCA-to-bare-wire shielded leads (in L, in R, out L) | any | 5 |
| 1 | R_TOP 10 kΩ + R_BOTTOM 1 kΩ, 1 % metal film | any | <1 |
| 1 | Heat-shrink, small enclosure or strain relief | any | 3 |
| 2 | BC547 NPN + R_B 100 kΩ + R_BE 100 kΩ + R_PU 10 kΩ per band (squelch buffers) | from kit | <1 |
| opt | Snap-on ferrites; 600:600 Ω transformers if hum | [Bourns SM-LP-5001E](https://www.mouser.com/ProductDetail/Bourns/SM-LP-5001E?qs=1dK%2Fvx87kV2hLBpgvZER%2Bg%3D%3D) | 5–10 |

## 8. Bench commissioning (operator only; automated tests never key the live rig)

1. **Radio settings:**
   - Set mode **"9600" = OFF**.
   - Unplug the front microphone for data work.
2. **RX:** run `arecord -D hw:CARD=CODEC -f S16_LE -r 48000 -c 2 -d 5 rx.wav`.
   - Confirm L = MAIN, R = SUB, and no clipping.
   - Tune both bands to 144.390 and confirm Direwolf decodes on channels 0 and 1.
   - **Squelch lines:** the buffer's inversion is already validated on the protoboard (§4, *Bench validation*); this step confirms the powered levels and end-to-end polarity. With radio-ctl running, open and close each band's squelch with the knob. Confirm the MAIN and SUB `squelch` events flip and the polarity is correct (set the `invert` default from what you see). Measure pin 6 with a DMM first: about 8 V closed and 0 V open, before connecting the transistor. Then check the FTDI pin **with R_PU powered**: ≈ 0.1 V when closed and ≈ 3.3 V when open (a near-rail swing — not the ≈88 mV seen unpowered on the bench).
   - (Only if using the software fallback.) Record about 10 s of no-signal hiss and 10 s of a full-quieting FM carrier on each band. Confirm the 2.5–3.5 kHz band energy drops clearly with the carrier present. This sets the default software-squelch threshold.
3. **TX, into a dummy load only:**
   1. Confirm pin 1 sees ≤ 0.32 V p-p at full software level.
   2. **Prove CAT PTT transmits DATA IN audio.** Check AFSK and voice on a second receiver.
   3. **Prove that in satellite mode, MAIN pin 1 modulates the SUB-band uplink.**
4. **If step 3.2 or 3.3 fails, use one of these fallbacks:**
   - **ACC(1) pin 4 MOD:** 100 mV rms, 10 kΩ; the same pad works. The manual says it is *"always applied to the modulation circuit"* (p. 53).
   - **For voice:** the front **MIC** input, fed from LINE OUT R through 1 µF + a 10 kΩ/100 Ω pad into MIC pin 1. Never touch MIC pin 2, which carries +8 V. This path gives the radio's own pre-emphasis, compressor and ALC.

## 9. Deferred: 9600 bps (G3RUH)

Not wired in this revision. To add it later:

- **RX:** MAIN pin 4 (DATA OUT, FM only, unfiltered discriminator) → line-in L, via an SPDT switch alongside pin 5.
- **TX:** the same pin 1. Turn set mode "9600" ON; this routes DATA IN to the 9600 limiter and breaks voice while it is on. Drive at 0.4 V p-p (p. 54). Use no transformer on this path.

The UCA202/222's 10 Hz low end already supports this, so adding 9600 later needs no new sound card.
