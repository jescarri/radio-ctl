# radio-ctl

<p align="center">
  <img src="docs/logo.png" alt="radio-ctl logo: a gopher wearing headphones at a transceiver, with a satellite overhead" width="400">
</p>

A modern control daemon for the **ICOM IC-910(H)** (2 m / 70 cm / 23 cm) over CI-V CAT.
One binary gives you:

- a **Hamlib-compatible `rigctld`** (TCP `:4532`) — Gpredict, WSJT-X, fldigi, CQRLOG,
  `rigctl -m 2`, … work unchanged. Its behaviour is verified byte-for-byte against
  upstream Hamlib's own `rigctld -m 3044`, both on the real radio (read-only) and on
  an emulator (writes);
- a **REST + WebSocket API** and a **web console** (`:8080`) that looks like the IC-910
  front panel, in dark and light themes, with keyboard frequency entry and live push of
  every change, including tuning on the radio's own front panel;
- **repeater, satellite and simplex consoles** backed by SQLite with YAML
  export/import; applying one sets up the radio in a single call;
- **satellite tracking**: the SatNOGS catalog with an IC-910 filter, CelesTrak orbital
  elements, pass prediction for your station, and a Doppler tracker that steers the
  radio through a pass — with a map, sky plot and the radio's frequencies live in the
  web console.

The story behind it is on my blog: **[RadioCTL: A rigctld-Inspired Service That Controls the Radio](https://jesus.identitylabs.mx/blog/radioctl-core/)**
(first of an [eight-part series](#blog-series)).

**Transmit safety:** radio-ctl never keys the transmitter unless started with
`--allow-transmit`. PTT, CW and VOX-on are refused in the rig layer *and* again in the
transport. `--read-only` refuses every CI-V frame that is not a pure query.

## Quick start

```bash
make build                                   # bin/radio-ctl, rigctl-golang, rigctl-live, civ-guard

# Emulator (no radio):
./bin/radio-ctl --fake-rig

# Real radio (receive-side control; transmit refused):
./bin/radio-ctl --device /dev/ttyUSB0 --baud 19200

# Look without touching anything:
./bin/radio-ctl --device /dev/ttyUSB0 --read-only
```

Then:

```bash
rigctl -m 2 -r localhost:4532 f m l STRENGTH       # Hamlib's own client
./bin/rigctl-golang F 145500000 M USB f m           # bundled rigctl-style client
curl -s localhost:8080/api/v1/state | jq            # REST
xdg-open http://localhost:8080/                     # browser console
curl -s -X POST localhost:8080/api/v1/presets/SO-50/apply   # satellite setup in one call
```

Guides: **[docs/USAGE.md](docs/USAGE.md)** (flags, API, presets, clients) ·
[docs/COMMANDS.md](docs/COMMANDS.md) (rigctld ↔ CI-V mapping, parity notes) ·
[docs/COMMISSIONING.md](docs/COMMISSIONING.md) (what this radio actually supports) ·
[docs/DESIGN.md](docs/DESIGN.md) (architecture).

## Blog series

1. [RadioCTL: A rigctld-Inspired Service That Controls the Radio](https://jesus.identitylabs.mx/blog/radioctl-core/)
2. [The Web Interface, Part 1: Audio, Buffers, and Direwolf](https://jesus.identitylabs.mx/blog/web-audio-direwolf/)
3. [The Web Interface, Part 2: Satellite Tracking](https://jesus.identitylabs.mx/blog/web-satellite-tracking/)
4. [Hardware for RadioCTL: the USB sound card, the audio interface, and the PTT circuit I had to build](https://jesus.identitylabs.mx/blog/ptt-hardware-interface/)
5. [benchctl: A CLI to Automate My Bench Equipment](https://jesus.identitylabs.mx/blog/benchctl-bench-automation/)
6. [Validating the PTT Circuit on the Bench](https://jesus.identitylabs.mx/blog/ptt-circuit-validation/)
7. [Keying the IC-910 from software: the PTT gate meets radio-ctl](https://jesus.identitylabs.mx/blog/radio-ctl-ptt-on-air/)
8. [radio-ctl in daily use: a tour of the web console](https://jesus.identitylabs.mx/blog/radio-ctl-web-console/)

## Architecture

```
 Gpredict / WSJT-X / rigctl -m 2          browser console, scripts
            │ rigctld TCP :4532                  │ REST + WebSocket :8080
   ┌────────▼─────────┐                 ┌────────▼─────────┐
   │ internal/rigctld │                 │   internal/api   │──── internal/preset
   │ (Hamlib parser,  │                 │ (REST, WS events │
   │  ERP, RPRT)      │                 │  + WS RPC)       │
   └────────┬─────────┘                 └────────┬─────────┘
            └──────────────┬─────────────────────┘
                   ┌───────▼────────┐  one operation lock = rigctld's global mutex
                   │   internal/rig │  Hamlib icom-backend semantics, VFO targeting,
                   │ (state engine) │  state cache, event bus, transmit interlock
                   └───────┬────────┘
                   ┌───────▼────────┐  echo discard, reply matching, ACK/NAK frames,
                   │internal/transport│ async (front-panel) routing, retry, guards
                   └───────┬────────┘
                       /dev/ttyUSB0 (CI-V 19200 8N1, addr 0x60)  — or FakeRig emulator
```

| Package / command | Role |
|---|---|
| `internal/civ` | CI-V framing, BCD codecs, command constants, read-only/transmit frame classification |
| `internal/transport` | `Link` (Hamlib `icom_one_transaction` semantics), `Serial`, guards, pty helper, `FakeRig` emulator |
| `internal/rig` | IC-910 model: every operation encoded exactly like Hamlib's icom backend; cache + events |
| `internal/rigctld` | Port of Hamlib `rigctl_parse.c`/`rigctld.c`: stream parser, command table, ERP, handshake |
| `internal/api` | REST + WebSocket |
| `internal/store` | SQLite catalog (satellites/transponders, repeaters, simplex, settings), YAML export/import |
| `internal/preset` | Applies repeater / satellite / simplex presets to the rig |
| `internal/orbit` | SGP4 look angles, passes, ground tracks, footprints, Doppler, grid locators |
| `internal/satdb` | SatNOGS DB / CelesTrak mirror and sync; catalog filters; SatNOGS → IC-910 transponders |
| `internal/tracker` | Doppler tracker: steers the downlink/uplink through a pass, follows the operator's tuning |
| `internal/rigctlclient` | rigctld client with reliable framing (used by the CLIs) |
| `cmd/radio-ctl` | The daemon |
| `cmd/rigctl-golang` | rigctl-compatible CLI |
| `cmd/rigctl-live` | Interactive console: rigctld commands + live WebSocket view |
| `cmd/civ-guard` | Read-only CI-V firewall (pty proxy) for safe live testing of any CAT client |
| `ui/` | Web console source (Svelte 5 + Vite) |
| `web/` | Embeds the built console (`web/dist`) |

## Testing

```bash
make test        # go test -race ./...  (unit + integration, emulator only)
make conformance # upstream Hamlib oracle tests (needs rigctld/rigctl from Hamlib installed)
make ui-test     # web console: svelte-check + Vitest + Playwright (fake-rig daemon, SatNOGS/CelesTrak fixtures)
```

- **Unit:** CI-V codecs, frame classification, link semantics (echo, NAK frames,
  collisions, stale replies, retries), every CI-V encoding.
- **Integration:** rigctld / REST / WebSocket / CLIs / presets / daemon end-to-end over
  the byte-level `FakeRig`, which mirrors this radio's probed behaviour (including the
  commands it NAKs).
- **Conformance:** a transcript captured from upstream `rigctld` on the live IC-910 is
  replayed byte-for-byte; upstream `rigctld -m 3044` is run against a second emulator
  over a pty and every response *and* every CI-V write is compared; Hamlib's
  `rigctl -m 2` drives radio-ctl through the real netrigctl handshake.

## Status

Implements docs/PLAN.md phases 1–3, the web console, the SQLite catalog and satellite
tracking (phase 5). API authentication is planned. Deliberate differences from
upstream (e.g. not clobbering VOX delay on `set_mode`, the transmit interlock) are listed
in [docs/COMMANDS.md](docs/COMMANDS.md#rigctld-parity-and-deliberate-deviations).
Hardware limits found during commissioning (no CAT RIT offset, no SWR/ALC meters, no
DCS, …) are in [docs/COMMISSIONING.md](docs/COMMISSIONING.md).

## License

radio-ctl is free software: you can redistribute it and/or modify it under the terms of
the GNU General Public License, version 3 or (at your option) any later version. See
[LICENSE](LICENSE).

`internal/rigctld` is a port of [Hamlib](https://github.com/Hamlib/Hamlib)'s
`rigctl_parse.c` and `rigctld.c` (GPL-2.0-or-later), © Stephane Fillod, Nate Bargmann,
Terry Embry and The Hamlib Group. The CI-V behaviour in `internal/rig` and
`internal/transport` follows Hamlib's Icom backend (LGPL-2.1-or-later), © Stephane Fillod
and the Hamlib contributors.
