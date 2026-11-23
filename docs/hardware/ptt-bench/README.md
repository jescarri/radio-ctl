# PTT gate — bench validation

Hardware validation of the IC-910 PTT keying gate (see
[`../ic910-ptt-correction.md`](../ic910-ptt-correction.md)) on the Siglent bench,
driven with [`benchctl`](../../../../siglent-ctl).

- **2026-11-14** — first run, **C2 = 1 µF**: core function PASS, 1 ms glitch **FAIL**
  (kept under [`results/c2-1uF/`](results/c2-1uF/)).
- **2026-11-15** — re-run, **C2 = 4.7 µF**: **PASS** — 1 ms glitch now rejected.

## Instruments

| Role | Model | Use |
|---|---|---|
| Function gen | SDG1032X | CH1 → RTS, CH2 → DTR (0–5 V) |
| Oscilloscope | SDS1104X-E | C1=RTS, C2=DTR, C3=Q4 base, C4=PTTP |
| Multimeter | SDM3045X | 5 V pull-up rail sanity check |
| Bench PSU | (external) | +5 V → 10 kΩ → PTTP (emulates radio pin-3 pull-up) |

Common ground across PSU / FG / scope / DUT. Plans in [`plans/`](plans/), captures
and figures in [`results/`](results/).

> **Scope note:** C4 (PTTP) is the trustworthy channel — clean 0–5 V. C3 (Q4 base,
> 200 mV/div) has an absolute vertical-offset drift between runs, so pass/fail is
> taken from C4, with C3 read for shape only.

## Wiring verification

`benchctl wiring verify` passed both runs: FG↔scope continuity good, 5 V rail
≈ 4.998 V. Expected C1/C2 cross-coupling (R9 ∥ R10 bridge RTS↔DTR, ~147 kΩ) is
harmless when both channels are actively driven.

## Results (C2 = 4.7 µF)

### Test A — static truth table — **PASS**

Keys only at RTS = 0, DTR = 5 (unchanged by the cap swap — DC behaviour is identical).

| RTS | DTR | Q4 base | PTTP | Keyed |
|---|---|---|---|---|
| 5 V | 5 V | — | 4.98 V | no |
| 5 V | 0 V | — | 4.98 V | no |
| 0 V | 0 V | — | 4.98 V | no |
| **0 V** | **5 V** | 0.69 V | **0.008 V** | **YES** |

### Test B — turn-on delay — 1.1 ms

![Test B](results/B-turnon.fig.png)

RTS falls → PTTP falls after **1.1 ms** (was 0.84 ms at 1 µF). Turn-on is limited by
Q3's charge current, not R2·C2, so it barely lengthened with the bigger cap.

### Test C — 1 ms glitch rejection — **PASS** (was FAIL)

![Test C](results/C-glitch.fig.png)

A 1 ms RTS-low glitch (DTR held 5 V) is **rejected**: PTTP (C4) stays steady at
**4.90 V** — no dip — while the Q4 base only bumps ~0.1 V, short of threshold. At 1 µF
this same glitch collapsed PTTP to 0 V. The fix works because the bigger cap shrinks
the base voltage excursion in the fixed 1 ms window.

### Test D — release (TX tail) — 9.1 ms

![Test D](results/D-tail.fig.png)

PTTP returns high in **9.1 ms** (was 2.1 ms); the base node decays over ~200 ms
(R3·C2 ≈ 47 kΩ × 4.7 µF). This ~4.4× scaling of the passive discharge confirms the
fitted cap is ~4.7 µF. A 9 ms TX tail is negligible for PTT.

## Summary

| Test | 1 µF | 4.7 µF |
|---|---|---|
| A truth table | PASS | **PASS** |
| B turn-on | 0.84 ms | 1.1 ms |
| C 1 ms glitch | **FAIL** | **PASS** |
| D release tail | 2.1 ms | 9.1 ms |

**Overall: PASS.** The gate keys only in the intended state and now rejects a 1 ms
glitch.

### Margin caveat

The rejection threshold ≈ the turn-on time, ~1.1 ms, so the 1 ms glitch passes with
~10 % margin — fine if the worst-case glitch is firmly ≤ 1 ms, thin if glitches can
run longer. More C2 is an inefficient lever here (turn-on is current-limited); for
robust multi-ms margin, raise **R2** (slows the charge current directly), accepting a
little less Q4 drive, and re-test.

## Reproduce

```sh
BC=../../../siglent-ctl/bin/benchctl
$BC wiring verify --plan plans/wiring.yaml
# Test A: drive each corner DC, read C4 with --settle (scope in auto trigger)
$BC apply plans/B-turnon.yaml && $BC scope capture 1 2 3 4 -o results/B-turnon.csv
$BC apply plans/C-glitch.yaml && $BC scope capture 1 2 3 4 -o results/C-glitch.csv
$BC apply plans/D-tail.yaml   && $BC scope capture 1 2 3 4 -o results/D-tail.csv
$BC safe
python3 analyze.py
```
