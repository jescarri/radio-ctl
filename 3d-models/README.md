# 3D models: radio interface enclosure

| Path | What |
|---|---|
| `MEASUREMENTS.md` | Critical board and connector dimensions, with sources and confidence |
| `measurements/` | Caliper and ruler photos cited in `MEASUREMENTS.md` (named by capture time) |
| `scan/radio-interface-pcb.*` | KIRI Engine 3D scan of the board (OBJ + material + texture; scale 0.969, see `MEASUREMENTS.md`) |
| `onshape/faceplates-test-print.fs` | FeatureScript for the two flat test faceplates used to verify the cutouts |
| `onshape/project-box.fs` | FeatureScript for the project box: base, lid and two slide-in faceplates |
| `stl/project-box/` | Print-ready STL export of the project box |

Onshape document: <https://cad.onshape.com/documents/cfbad3d57a0595358a060b63>
(the faceplate test and the project box live in separate branches of that document; each `.fs` file links its workspace).

## Project box

- Outer size 128.05 × 83.1 × 40 mm, 4 mm vertical corner radius, 1.5 mm edge radius on lid top and base bottom.
- 15 mm of extra room on each non-connector side of the PCB (30 mm total).
- Faceplates (3 mm) slide into 0.2 mm-clearance grooves in the base and are captured by grooves in the lid.
- Mini-DIN faceplate carries 3 × Ø 5.2 holes for 5 mm LEDs (12 mm pitch, 20 mm above the PCB top).
- PCB sits on four corner pads, bottom 5 mm above the box floor; side fences locate it in X.
- RCA side leaves 3.0 mm between PCB edge and faceplate for the RCA flange (1.5–2.7 mm, unconfirmed).

### Printing (Bambu Lab P1S)

| Part | Orientation |
|---|---|
| `box-base.stl` | upright, floor on the bed |
| `box-lid.stl` | upside down, top face on the bed |
| `faceplate-mini-din.stl`, `faceplate-rca.stl` | flat |

### Hardware

- 4 × M3 heat-set inserts (OD 4.6–5, L 5.7) into Ø 4.0 × 6.5 holes in the base bosses.
- 4 × M3 × 8 socket-head screws (Ø 3.4 clearance, Ø 6.4 × 2.5 counterbore in the lid).
- 3 × 5 mm LEDs (press fit).

Assembly: fit both faceplates onto the PCB connectors, lower the assembly into the base, then screw the lid down.
