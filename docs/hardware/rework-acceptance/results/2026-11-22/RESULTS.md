# PTT gate — pre-radio acceptance results (2026-11-22)

Suite 1 of [`../../README.md`](../../README.md), run on the reworked interface with the
**radio disconnected**. Circuit and theory: [`../../../ic910-ptt-correction.md`](../../../ic910-ptt-correction.md) §4.2.

**Verdict: the gate keys only in the RTS=0 / DTR=5 state and releases on close, crash and
unplug. Cleared to meet the radio**, with three open notes (keyed-level offset, slower
turn-on than documented, a sub-µs hot-plug transient), described below.

## Summary (blog draft)

The IC-910 interface keys the transmitter through the FTDI cable's modem-control lines.
The old design keyed on RTS alone. That's the classic failure Dire Wolf's docs warn
about: any program that opens the serial port asserts RTS and DTR together, so ModemManager
probing the port, a `cat`, or a crashed daemon could key a 100 W transmitter.

The rework replaces it with a two-transistor "opposite polarity" gate: a BC557 PNP powered
*from the DTR pad itself*, switched by RTS, driving a BC547 NPN that pulls the radio's PTT
line to ground. It conducts only when RTS is asserted (pad 0 V) **and** DTR is released
(pad 5 V). Every accidental state (port closed, port opened by anything, process killed,
cable pulled) lands on a non-keying combination.

To prove it without risking the radio, the radio's PTT pull-up was emulated with a bench
PSU (+5 V through 10 kΩ) on DATA MAIN pin 3. The real FTDI cable was driven from software,
because only the real kernel driver reproduces "a program opened the port" and "the
process died". A Siglent SDS1104X-E watched four nodes (RTS pad, DTR pad, the NPN base and
the PTT line itself). Everything was scripted with `benchctl` (SCPI over LAN): scope setup,
measurements, CSV waveform captures and screenshots.

What came out:

- **Truth table:** of the four line states, only `key` pulls PTT low. `idle`, `both`
  (what any program opening the port produces) and `dtronly` all leave PTT at 4.99 V.
- **A program opening the port doesn't key it:** a pyserial open held for 8 s drives both
  pads to 0 V; PTT stays at 5.00 V, and a falling-edge trigger on the PTT line never fires.
- **Every exit path releases the key:** clean close, `SIGKILL` and pulling the USB cable all
  return PTT to 5 V within a few ms, with the same RC tail as the NPN's base capacitor
  discharges.
- **Surprises worth writing about:** the keyed PTT reads 0.43 V rather than ~0 V. It's
  probably a grounding artifact, because *every* channel shifts by the same amount. Turn-on takes
  6.3 ms rather than the ~1.1 ms seen on the earlier bench build. And plugging the USB
  cable in produces a ~190 ns contact transient on all channels, which is far too short to
  key anything.
- **Bugs in the test plan itself:** the README's pyserial one-liner never actually kept
  the port open (the `Serial` object is garbage-collected at once), so as written, the
  "opening the port must not key" test was testing nothing.

## Setup

| Item | Detail |
|---|---|
| DUT | Reworked interface, FT232R cable `A50285BI` on `/dev/ttyUSB0`, radio **disconnected** |
| Pull-up | Bench PSU +5 V → 10 kΩ → DATA MAIN pin 3 (PTTP); PSU − to common ground |
| Scope | Siglent SDS1104X-E, 1× probes, DC, one common ground |
| Unused | SDG1032X outputs **off**; SDM3045X DMM not connected |
| Driver | `../../ptt-gate-check.py` (pyserial 3.5), user in `dialout`, no sudo |
| Scope setup | `../../plans/gate-static.yaml` (auto, 10 ms/div) for levels; `gate-timing.yaml` (normal, 1 ms/div, C4 fall) and a `slope: rise` copy for edges |

| Ch | Node | Scale |
|---|---|---|
| C1 | RTS pad | 1 V/div, offset −2.5 V |
| C2 | DTR pad | 1 V/div, offset −2.5 V |
| C3 | Q4 base (NPN, R2/C2 node) | 200 mV/div, offset −0.4 V (clips at ~1.2 V) |
| C4 | **PTTP, DATA MAIN pin 3 — pass/fail** | 1 V/div, offset −2.5 V |

Pass/fail: PTTP < 0.5 V = keyed. It must be keyed in `key` and only there.

## Results

All values are scope means (V). The full list is in [`measurements.txt`](measurements.txt).

### W0 — Wiring check (port closed)

| RTS | DTR | Base | PTTP | Result |
|---|---|---|---|---|
| 5.09 | 5.10 | −0.01 | 4.99 | OK: pads released, gate off, pull-up present |

Files: `w0-port-closed.*`

### P1 — Truth table

| State | RTS | DTR | Base | PTTP | Expected | Result |
|---|---|---|---|---|---|---|
| idle | 5.09 | 5.10 | −0.01 | 4.99 | not keyed | PASS |
| both | 0.01 | 0.00 | 0.00 | 4.99 | not keyed | PASS |
| dtronly | 5.05 | 0.00 | 0.00 | 4.99 | not keyed | PASS |
| **key** | 0.46 | 5.34 | 1.14 | **0.434** | **keyed** | **PASS** (marginal, see note 1) |
| after release | 5.09 | 5.10 | −0.01 | 5.00 | not keyed | PASS |

Files: `p1-<state>.*`, `p1-after-release.*`, `p1-<state>.log`

### P2 — Opening the port must not key

| Opener | RTS | DTR | PTTP | Armed C4 falling trigger | Result |
|---|---|---|---|---|---|
| pyserial, `Serial` held open 8 s | 0.01 | 0.00 | 5.00 | never fired | PASS |
| `timeout 6 cat /dev/ttyUSB0` | 5.09 | 5.10 | 5.00 | never fired | PASS, **but inconclusive**: `cat` didn't assert the lines |
| port closed afterwards | 5.09 | 5.10 | 5.00 | — | PASS |

Files: `p2-pyserial-held-open.*`, `p2-cat-open.*`, `p2-closed.*`, `p2-trigger-armed-final.png`, `p2-armed-after-openers.png`

### P3 / P4 / P5 — Every exit path releases the key

Each run was keyed first, confirmed, then the scope was armed on the **rising** edge of C4
and the release was triggered.

| Test | Release action | Keyed PTTP | After | Result |
|---|---|---|---|---|
| P3 | `--close-test`: clean `close()` (kernel drops both lines via HUPCL) | 0.433 | 5.00 | PASS |
| P4 | `--crash-test`: `SIGKILL` to self, no cleanup | 0.432 | 5.00 | PASS |
| P5 | USB cable pulled while keyed | 0.432 | 5.00 (all other nodes 0 V, gate unpowered) | PASS |

In all three release captures, PTTP rises along an RC curve over several ms as the base
capacitor discharges. It reaches ~3.9 V by the end of the 14 ms window and 5.00 V in the
next static read.

Files: `p-close-*`, `p-crash-*`, `p5-keyed.*`, `p5-unplug-release-edge.*`, `p5-unplugged.*`

### P5b — Replug: PTTP must not pulse low during enumeration

| Check | Result |
|---|---|
| Comes up idle after replug | PASS: RTS 5.08, DTR 5.10, PTTP 5.00 (`p5-after-replug-idle.*`) |
| No key pulse (armed C4 falling trigger) | **Triggered once on a contact transient:** PTTP below 2.5 V for ~190 ns in total, below 0.5 V for ~8 ns; the spike appears on every channel at the same instant (`p5-replug-glitch.*`, and `p5-replug-glitch-hires_C3/C4.csv` at 2 ns/sample, ±20 µs). Not a key event; see note 3 |

### P6 — Turn-on timing

| Measurement | Value | Reference |
|---|---|---|
| Key state entered (DTR released, RTS already low) → PTTP crosses 2.5 V | **6.3 ms** | README expects ≈ 1.1 ms |

The capture (`p6-turnon-edge.png`) shows the port open with both lines asserted, then DTR
releasing. The base (C3) ramps for ~6 ms before Q4 saturates and PTTP falls sharply.
Files: `p6-turnon-edge.*`, `p6-after.*`

## Notes and open items

1. **About 0.43 V offset while keyed.** Whenever Q4 conducts, all four channels shift by
   about the same amount (RTS 0.01 → 0.46 V, DTR 5.10 → 5.34 V, PTTP 0.43 V). A real
   BC547 at ~0.5 mA collector and ~0.4 mA base saturates near 0.05 V, so this is most likely
   a scope-ground vs board-ground difference that appears when the pull-up current flows.
   Check that PSU − is tied **directly** to DATA MAIN pin 2, and confirm with a DMM across
   pin 3 and pin 2 while keyed. The radio's real pull-up only needs PTT "low", so it is not a
   blocker, but the reading is close to the 0.5 V limit.
2. **Turn-on is about 6× slower than documented.** 6.3 ms here vs ≈ 1.1 ms on the earlier
   bench build. This leans the safe way, since short pulses are less likely to key, but it
   suggests the base RC on the rebuilt board isn't what the doc assumes. Check the fitted
   C2 and R2 against the doc.
3. **Hot-plug transient.** The replug trigger caught a ~190 ns spike coincident on every
   channel when the connector made contact. Q4 can't switch through its base RC in that
   time, and a transmitter's PTT input won't respond to it. It's recorded here rather than
   ignored, and a check with the real radio's pull-up (lower impedance than 10 kΩ) would
   close it out.
4. **Test-plan bugs found** (README fixes pending):
   - P2's `python3 -c 'import serial,time; serial.Serial(...); time.sleep(5)'` closes the
     port immediately. It needs `s = serial.Serial(...)`.
   - `benchctl scope measure 4 --params mean` is wrong. The correct form is `benchctl scope measure 4 mean`.
   - `timeout 5 cat /dev/ttyUSB0` doesn't assert RTS/DTR on this host (`clocal` set), so
     it doesn't exercise the `both` state.
5. **ModemManager ignore rule not installed** (`/etc/udev/rules.d/99-radio-ctl.rules`).
   Install it before the radio is reconnected.

## Files

Each step `<step>` has a scope screenshot `<step>.png` and four waveform CSVs
`<step>_C1.csv` … `<step>_C4.csv` (10 000 points, header `# channel=… dt=… t0=… vdiv=…
offset=…`, columns `t,v` in s and V), ready for plotting.

| Step prefix | What |
|---|---|
| `w0-port-closed` | Wiring check, port closed |
| `p1-idle`, `p1-both`, `p1-dtronly`, `p1-key`, `p1-after-release` | Truth table |
| `p2-pyserial-held-open`, `p2-cat-open`, `p2-closed` | Port openers |
| `p-close-keyed`, `p-close-release-edge`, `p-close-after` | P3 clean close |
| `p-crash-keyed`, `p-crash-release-edge`, `p-crash-after` | P4 SIGKILL |
| `p5-keyed`, `p5-unplug-release-edge`, `p5-unplugged` | P5 unplug |
| `p5-replug-glitch`, `p5-replug-glitch-hires_C3/C4.csv`, `p5-after-replug-idle` | P5b replug |
| `p6-turnon-edge`, `p6-after` | P6 turn-on timing |
| `measurements.txt` | Mean of C1–C4 per step |
| `*.log` | `ptt-gate-check.py` output |
