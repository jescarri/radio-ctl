# Reworked interface — pre-radio acceptance tests

Acceptance tests for the audio interface **after the 2026-11 rework** (desolder of
the old build, the new two-transistor PTT gate added, cable re-made). Run these on
the host that has the interface plugged in, **before** the radio is reconnected.

Two suites, both runnable with the **radio disconnected**:

1. **PTT gate** — prove the RTS∧¬DTR keying gate keys only in the intended state and
   is off in every other state. Lines driven by the real FTDI cable in software; PTTP
   read on the scope (C4) or a DMM against an emulated pull-up. **No radio connection,
   no function generator.**
2. **MAIN audio path** — re-verify receive audio on the **MAIN** channel only
   (DATA MAIN pin 5 → UCA202 LINE IN L), fed from the function generator, not the
   radio.

References: gate circuit and theory in
[`../ic910-ptt-correction.md`](../ic910-ptt-correction.md) §4.2/§7; Siglent
function-generator bench runs (glitch/timing) in
[`../ptt-bench/`](../ptt-bench/README.md); audio paths in
[`../ic910-audio-interface.md`](../ic910-audio-interface.md) §4.

> This suite is the **host-side, software-driven** version of §7.1 of the PTT
> correction doc: the real FTDI drives the lines, the scope (or a DMM) observes. The
> dynamic glitch/turn-on/tail numbers are already covered on the Siglent bench
> (`../ptt-bench/`, C2 = 4.7 µF, PASS) and are **not** repeated here.

## Safety — read first

- **The radio stays disconnected for every test on this page.** The only thing on
  PTTP (DATA MAIN pin 3) is the emulated pull-up below.
- Keying = PTTP pulled to ~0 V. If any *non-key* state pulls PTTP low, **stop** — that
  state would key the radio. Do not connect the radio until it is fixed.
- Apply the ModemManager ignore rule (PTT correction doc §6) and re-plug the cable,
  so ModemManager can't grab `/dev/ttyUSB0` mid-test:

  ```
  # /etc/udev/rules.d/99-radio-ctl.rules
  ACTION=="add", SUBSYSTEM=="tty", ATTRS{idVendor}=="0403", ATTRS{idProduct}=="6001", ATTRS{serial}=="A50285BI", ENV{ID_MM_DEVICE_IGNORE}="1"
  ```
  `sudo udevadm control --reload && sudo udevadm trigger`, then re-plug.
- Stop radio-ctl / rigctld / Direwolf first — they hold the CI-V port.

---

## Suite 1 — PTT gate (radio disconnected)

### Do you need a function generator? — No (for the gate)

The RTS/DTR lines are driven **in software through the real FTDI cable** by
`ptt-gate-check.py`, **not** by a function generator. That is the whole point: only
the real serial driver reproduces the states that matter — "a program opened the
port" (both lines asserted), "the process crashed" (kernel releases both) and "the
cable was unplugged". The **scope is an observer only** here. The SDG-driven,
function-generator version (precise 1 ms glitch, turn-on, tail) is already done and
PASSing in [`../ptt-bench/`](../ptt-bench/README.md) and is not repeated.

(A function generator **is** needed for Suite 2, to stand in for the radio's audio.)

### Scope + PSU wiring

Emulate the radio's pin-3 pull-up so the open-collector output (Q4, BC547 NPN) has
something to pull down, and tap the four nodes with the scope. **One common ground**
for the PSU, the FTDI cable and every scope probe ground clip.

```
  +5 V (bench PSU) ──[ 10 kΩ ]──●──────────── DATA MAIN pin 3 (PTTP) = Q4 collector
                                │
                           (scope C4) ─────────▶ pass/fail channel
                                │
  PSU GND ─ FTDI GND ─ scope GND ●───────────── one ground node
```

Scope channel map (same as the `../ptt-bench/` rig; all probes 1×, DC coupled,
ground clip to the common ground node):

| Ch | Node | Reads | Role |
|----|------|-------|------|
| **C1** | RTS pad (FTDI) | 0 V asserted / 5 V released | input |
| **C2** | DTR pad (FTDI) | 0 V asserted / 5 V released | input |
| **C3** | Q4 base (BC547 base = R2/C2 debounce node) | ~0.7 V when keying | shape only¹ |
| **C4** | **PTTP = DATA MAIN pin 3** (Q4 collector, on the 10 kΩ pull-up) | **0 V keyed / ~5 V not** | **pass/fail** |

¹ C3 (200 mV/div) has shown a vertical-offset drift between runs on this rig; read it
for shape, take pass/fail from C4. A DMM on PTTP also works in place of C4.

Line sense (FT232R, active-low): **asserted → pad 0 V**, **released → pad ~5 V**. The
gate keys **only** at **RTS = 0 V and DTR = 5 V**. Scope setup is scripted in
[`plans/gate-static.yaml`](plans/gate-static.yaml) (static read) and
[`plans/gate-timing.yaml`](plans/gate-timing.yaml) (edge-triggered timing).

### Pad-level sanity (do this first)

Before trusting the logic, confirm the EEPROM isn't inverting the lines. With the
cable plugged and nothing holding the port, the released pads sit high:

```sh
sudo scripts/ftdi-eeprom-backup.sh     # read-only; confirm invert_rts/invert_dtr are OFF
```

Bring up the scope, then park each state and read the **RTS and DTR pads** on C1/C2:

```sh
benchctl apply plans/gate-static.yaml      # sets up C1..C4, auto trigger
sudo ./ptt-gate-check.py --hold key        # C1 (RTS) ~0 V, C2 (DTR) ~5 V
sudo ./ptt-gate-check.py --hold idle       # C1 and C2 both ~5 V
```

If a pad reads inverted, the EEPROM has `invert_rts`/`invert_dtr` set — fix that
before continuing (correction doc §4.3).

### Test P1 — truth table (core function)

Leave `plans/gate-static.yaml` applied. In one shell park each state; in another read
C4 (or let the script prompt you for the C4/DMM value):

```sh
# shell A — hold each state in turn:
sudo ./ptt-gate-check.py --hold idle   # then both, dtronly, key
# shell B — read PTTP for each:
benchctl scope measure 4 mean
benchctl scope capture 1 2 3 4 -o results/gate-key.csv   # archive the TX state

# or, DMM-only, no second shell — the guided walk prompts for each reading:
sudo ./ptt-gate-check.py
```

Expected (PTTP = C4):

| State     | RTS pad | DTR pad | PTTP (DMM) | Keyed? |
|-----------|---------|---------|------------|--------|
| idle      | 5 V     | 5 V     | ~5 V       | no     |
| both      | 0 V     | 0 V     | ~5 V       | no     |
| dtronly   | 5 V     | 0 V     | ~5 V       | no     |
| **key**   | **0 V** | **5 V** | **~0 V**   | **YES**|

**PASS** = PTTP is low (< 0.5 V) in the `key` state only and high in the other three.
The script prints PASS/FAIL per row and overall.

### Test P2 — "any program opens the port" must NOT key

The dangerous legacy failure: a plain program opening `/dev/ttyUSB0` asserts both
lines. With this gate that is the `both` state → no key. Prove it with a real opener
while watching **C4** (or a DMM) — run these **without** `ptt-gate-check.py` holding
the port:

| Step | Command | C4 / PTTP expected |
|------|---------|--------------------|
| pyserial default open (asserts both) | `python3 -c 'import serial,time; s=serial.Serial("/dev/ttyUSB0"); time.sleep(5)'` (keep the object: an unassigned `Serial` closes at once) | stays ~5 V |
| raw read | `timeout 5 cat /dev/ttyUSB0` | stays ~5 V (on this host `cat` didn't assert the lines, so this row is weak; the pyserial row is the real test) |
| nothing running (port closed) | — | ~5 V |

Tip: `benchctl apply plans/gate-timing.yaml` arms C4 to trigger on a falling edge, so
a spurious key-down during any of these steps is captured rather than missed.

### Test P3 — clean close releases the key

```sh
sudo ./ptt-gate-check.py --close-test
```

Keys, waits for you to confirm PTTP ~0 V, then closes the port. C4/PTTP **must** snap
to ~5 V (kernel releases both lines on close via `HUPCL`). **FAIL** if it stays at
0 V. Arm `plans/gate-timing.yaml` with `slope: rise` to capture the release edge.

### Test P4 — crash releases the key

```sh
sudo ./ptt-gate-check.py --crash-test
```

Keys, then `SIGKILL`s itself (no cleanup runs). C4/PTTP **must** snap to ~5 V — the
kernel still closes the fd on process death. **FAIL** if it stays at 0 V.

### Test P5 — unplug releases the key (manual)

With the port keyed (`--hold key`), **pull the USB cable**. C4/PTTP must go to ~5 V
(the gate loses its DTR supply — correction doc §4.2). Re-plug; it must come up idle,
never pulsing low during enumeration — watch C4 (arm `plans/gate-timing.yaml`).

### Test P6 — turn-on / release timing (optional)

Only to confirm the re-made board matches the SDG bench. Arm the edge trigger, then
create the edge in software:

```sh
benchctl apply plans/gate-timing.yaml                 # trigger C4 falling
sudo ./ptt-gate-check.py --hold key                   # creates the turn-on edge
benchctl scope capture 1 2 3 4 -o results/gate-turnon.csv
```

Expect turn-on ≈ 1.1 ms (C1 falls → C4 falls) and, with `slope: rise`, a release tail
of a few ms. These already PASS on the SDG bench ([`../ptt-bench/`](../ptt-bench/README.md)).

### Record

Log readings under [`results/`](results/) (e.g. `results/ptt-gate-2026-11-21.txt`).
Gate is cleared to meet the radio only when **P1 PASS and P2–P5 all unkey**.

---

## Suite 2 — MAIN audio path (radio disconnected)

Re-verify **MAIN receive only** after the cable re-make: DATA MAIN pin 5 (AF OUT) →
UCA202 **LINE IN L**. The rework did not touch SUB, so SUB is out of scope here.

### Do you need a function generator? — Yes (for audio)

The radio normally produces AF OUT; with it unplugged, the **function generator
stands in for it**. The RX path has **no divider** (the divider is only on the
card→radio TX path), so drive the card's line-in directly at radio level.

### Rig

```
  FG CH1  1 kHz, 0.85 Vpp (≈0.3 Vrms) ──▶ DATA MAIN pin 5 (AF OUT wire) ─▶ UCA202 LINE IN L tip
  FG GND ─────────────────────────────── DATA MAIN pin 2 (GND) ───────────  UCA202 LINE IN L sleeve
  (optional) scope C1 across pin 5 / pin 2 to confirm the injected level
```

Scripted in [`plans/audio-main-tone.yaml`](plans/audio-main-tone.yaml):

```sh
benchctl apply plans/audio-main-tone.yaml    # FG CH1 on; C1 shows ~0.85 Vpp, ~1 kHz
```

Why 0.85 Vpp: the radio's AF OUT maxes at 300 mV rms ≈ 0.85 V p-p, so this is the
worst-case level into the 27 kΩ line-in (no clipping, matches `audio-rx-check.py`'s
100–300 mV rms expectation). Leave SUB (LINE IN R) open or grounded. Set the UCA202 as
the default capture card. Run `benchctl safe` to drop the tone when done.

### Test A1 — MAIN tone capture

```sh
# L = MAIN, R = SUB; we only judge the L / MAIN column.
./audio-rx-check.py --json | tee results/audio-main-2026-11-21.json
```

- Use the real capture device if it isn't the default:
  `./audio-rx-check.py --device hw:CARD=CODEC --json`
- `--expect` is skipped on purpose: it demands two tones (`L,R`) and SUB is unfed
  here. Read the **L / MAIN** block only: dominant tone ≈ 1000 Hz, level in range, no
  clipping, low distortion/noise, DC offset near 0. SUB (R) will read "no signal" /
  WARN — that's expected and ignored here.

### Test A2 — cable integrity (wiggle)

```sh
./audio-rx-check.py --watch
```

Flex the re-made MAIN cable and connector near the plug. The L/MAIN tone and level
must stay steady — no dropouts, crackle or level jumps. Catches cold joints and
marginal strain relief from the re-make.

### Test A3 — channel mapping / no swap

With the tone on **MAIN only**, confirm the reported dominant tone lands on
**L / MAIN**, while R / SUB reads "no signal". If the tone appears on R instead, the
LINE IN L/R leads are swapped — fix before reconnecting the radio.

### Pass criteria

MAIN RX accepted when A1 shows **PASS on L/MAIN**, A2 is stable under wiggle, and A3
puts the signal on L. Exit status: `0` all PASS, `1` a WARN, `2` a FAIL.

---

## Results index

| Date | Suite | Outcome | File |
|------|-------|---------|------|
| 2026-11-22 | PTT gate (P1–P6, P5 unplug/replug) | PASS, notes on keyed offset and turn-on | [`results/2026-11-22/RESULTS.md`](results/2026-11-22/RESULTS.md) |
| 2026-11-22 | radio-ctl `--ptt rts-dtr` on the bench + on air | PASS | [`results/2026-11-22-radio-ctl/RESULTS.md`](results/2026-11-22-radio-ctl/RESULTS.md) |
| | MAIN audio | not run | |
