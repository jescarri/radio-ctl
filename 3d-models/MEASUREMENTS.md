# Radio interface PCB: faceplate measurements

Sources: caliper photos in `measurements/` (PXL_20261213_*), KIRI scan in `scan/radio-interface-pcb.obj`.
The scan is roughly in metres; calibrated scale = **0.969** (from the 67.32 mm mini-DIN span).
With that scale the board comes out at 89.6 × 70.3 mm, which matches the calipers.

Confidence: **H** = caliper, cross-checked · **M** = scan or photo, single source · **L** = conflicting, re-measure.

## Coordinate system (per face)

- Look at the face **from outside the case**, board component-side up.
- **X**: mm from the board's left edge in that view.
- **Z**: mm above the **PCB top (component) surface**. Negative = below the top surface.
- PCB thickness **1.5 mm** (measured by user).

## Board

| Item | Value | Conf | Source |
|---|---|---|---|
| Connector edges (both faces) length | 90.05 | H | caliper (231253303), scan 89.6 |
| Depth between the two faces | 70.10 | H | caliper (231315344), scan 70.3 |
| Thickness | 1.5 | H | user measurement |

## Face A: mini-DIN side (2× 6-pin mini-DIN)

| Item | Value | Conf | Source |
|---|---|---|---|
| Board left edge → left DIN left edge | 10.08 | H | caliper (231150191); scan 10.1 |
| Outer span, left DIN left edge → right DIN right edge | 67.32 | H | caliper (231117896); scan 67.24 |
| DIN body width | 13.62 (scan 14.0) | M | caliper (231220877), interpretation assumed |
| DIN body top above PCB top | 12.6 (14.12 − 1.5) | H | caliper (231233820); scan 12.4 |
| **Left DIN**: X 10.08 – 23.70, centre X **16.9** | | H/M | derived |
| **Right DIN**: X 63.78 – 77.40, centre X **70.6** | | H/M | derived |
| Right DIN right edge → board right edge | 12.65 | M | derived |
| Socket centre height Z | ≈ 6.2 | M | half of body height |
| DIN front face vs PCB edge | flush (scan, ±0.5) | M | scan |

Cutout: Ø 13 round (user-specified). Plug overmold Ø 11.07 (calipers 050431042/050431952). Ø 11 was too tight on the test print.

## Face B: audio/RCA side (3.5 mm jack, mini-USB, 2× stacked dual RCA)

Horizontal positions come from the round-2 photos (PXL_20261213_2353xx–2356xx). Ruler 235421346 runs along the full board edge (≈14.85 px/mm).

| Item | X range | Centre X | Centre Z | Conf | Source |
|---|---|---|---|---|---|
| 3.5 mm jack ring (OD ≈ 6.2) | 15.2 – 21.4 | **18.3** | ≈ 3.0 (±1) | H (X) | caliper 21.54 to ring edge, ruler, scan |
| 3.5 mm jack body | 12.3 – 24.8 | | top ≈ 4.8 | M | ruler, scan |
| Mini-USB receptacle (7.7 × 3.9) | 37.3 – 45.0 | **41.2** | ≈ 6.5 (top 8.4) | M/H | ruler; 9.91 caliper = top above PCB bottom |
| FTDI module PCB | 32.2 – 50.2 | | | M | ruler |
| Left RCA block body | 51.1 – 65.0 | **58.05** | | H | ruler + 13.89 caliper; scan 58.1 |
| Gap between blocks | 65.0 – 73.0 | | | H | caliper 8.02 |
| Right RCA block body | 73.0 – 86.9 | **79.95** | | H | 13.89 + 8.02; scan 79.7 |
| Right block → board right edge | 3.1 | | | M | derived |

RCA block details:

| Item | Value | Conf | Source |
|---|---|---|---|
| Block body width | 13.89 | H | caliper 235301039 |
| Centre-to-centre pitch | 21.91 | H | 13.89 + 8.02; scan 21.6 |
| Barrel OD | 8.38 / 8.32 | H | caliper |
| Block top above PCB top | **27.0** | H | level photos 000142732 / 000326992 (27.0, 27.1); scan 26.8. The 22.45 caliper reading is superseded |
| Lower (red) barrel centre Z | **5.4** (±0.5) | H | level photos: 4.9 / 5.9 |
| Upper (white) barrel centre Z | **20.7** (±0.5) | H | level photos: 20.2 / 21.2; pitch 15.3 |
| Mounting ears | 1 hole each side, centre Z **13.9**, hole pitch ≈ 14 (centred on block), Ø ≈ 2.6 | M | level photos |
| Barrel X | centred on block body (apparent offsets in photos are parallax) | M | photos |
| Front flange past PCB edge | ≈ 1.5 – 2.7 (2.73 caliper?) | L | scan; unconfirmed |

Z values for the RCA blocks come from the two level, straight-on photos (PXL_20261214_000142732, PXL_20261214_000326992). The ruler stands on the PCB top.

Openings (test print 1 confirmed the RCA holes fit):
- RCA: Ø 11 round per barrel (Ø 10 fit on test print 1; widened for easier plug insertion) at (58.05, 5.4), (58.05, 20.7), (79.95, 5.4), (79.95, 20.7). Optional M2.5 holes at the ear positions (block centre ± 7, Z 13.9).
- Jack: Ø 10.5 round at (18.3, 3.0). Plug overmold Ø 9.24 (caliper 050317853). Ø 8 was too small on the test print.
- Mini-USB: 12 × 9.5 opening at (41.2, 6.5). Plug overmold 10.77 × 8.26 (calipers 050333545, 050343651). 11 × 8 was too small on the test print.

## Superseded readings

- **30.88 / 30.56** (230850244, 230919900): don't fit 2 × 13.89 + 8.02 = 35.8. Ignored.
- **45.28** (231041997): target still unclear. Ignored.
- **13.62** (231220877): taken as mini-DIN body width (scan says 14.0).
- PCB thickness: 1.5 (user-confirmed).
