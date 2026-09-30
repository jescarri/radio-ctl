# radio-ctl

A Go control surface for the **ICOM IC-910(H)** HF/VHF/UHF transceiver, driven over CI-V CAT. It gives you one authoritative radio state engine with two ways to talk to it — a **rigctld-compatible wire protocol** (so Gpredict, fldigi, and any `rigctl` client just work) and an **HTTP + WebSocket control plane** for a Web UI.

Built against Hamlib master as the protocol ground truth. No external rig daemon required: this *is* the daemon.

## What it does

- **Full rigctl command parity** — frequency, mode, VFO, split, RIT/XIT, meters, memory, tones (CTCSS/DCS), PTT/DCD, and more, over the standard rigctld TCP protocol (default `:4532`).
- **Modern + legacy responses** — `RPRT <code>` by default; Hamlib 4.x `OK`/`ERR` behind a flag for old clients.
- **Web control plane** — REST endpoints for state/freq/mode/PTT/meters/memory/satellite/bandscope, plus a live WebSocket event stream (state changes, PTT, DCD, meters).
- **One writer, no contention** — a single serialized CI-V writer with a **write-priority lane**, so continuous control writes (e.g. Gpredict driving the VFOs) are never starved by background meter polling.
- **IC-910H extras** — satellite uplink/downlink pairing, bandscope panel, extended menu (VOX delay, RTTY firmware flag, DCS), and a memory manager with JSON import/export.
- **Runs without hardware** — a built-in IC-910 `FakeRig` emulator for development and testing.

## Quick start

```bash
# 1. Build
go build -o bin/radio-ctl ./cmd/radio-ctl
go build -o bin/rigctl-golang ./cmd/rigctl-golang

# 2a. Run against the built-in emulator (no radio needed)
./bin/radio-ctl --fake-rig

# 2b. …or against a real IC-910 on /dev/ttyUSB0 @ 19200 baud
./bin/radio-ctl --device /dev/ttyUSB0 --baud 19200

# 3. Talk to it — rigctld wire protocol (default localhost:4532)
./bin/rigctl-golang f                 # get_freq
./bin/rigctl-golang F 145000000       # set_freq 145 MHz
./bin/rigctl-golang M USB             # set_mode USB

# …or the HTTP control plane (default localhost:8080)
curl -s localhost:8080/api/v1/state
```

Then open `ws://localhost:8080/ws` in a WebSocket client for the live event stream.

**Full guide:** see [docs/USAGE.md](docs/USAGE.md) — daemon flags, the complete CLI reference, HTTP + WS API, real-radio hookup, and troubleshooting.

## Architecture

```
                 ┌─────────────────────────────────────────────┐
  rigctl client  │                radio-ctl daemon             │   Web UI
  (Gpredict,     │                                                 │
   fldigi, …)    │   ┌──────────┐   ┌──────────────────────┐      │
 ──TCP :4532────▶│   │ rigctld  │   │  HTTP + WebSocket    │◀─────┼── REST / WS
                 │   │ wire eng.│   │  control plane       │      │
                 │   └────┬─────┘   └──────────┬───────────┘      │
                 │        │  dispatch          │                  │
                 │        ▼                    ▼                  │
                 │   ┌─────────────────────────────────────┐      │
                 │   │     rig — one authoritative         │      │
                 │   │     IC-910 state engine (Command)   │      │
                 │   └──────────────────┬──────────────────┘      │
                 │                      ▼                         │
                 │        single serialized CI-V writer           │
                 │        (write-priority lane)                   │
                 └──────────────────┬─────────────────────────────┘
                                    ▼  half-duplex serial, 19200 baud
                                 IC-910(H)
```

Both surfaces dispatch into the **same** `rig.Command` interface over **one** CI-V writer, so a rigctl client and a Web UI can drive the same radio simultaneously without racing on the wire.

| Package | Role |
|---------|------|
| `internal/civ` | CI-V frame codec, BCD frequency encoding, IC-910 command/mode constants |
| `internal/transport` | Serial transport (8N1), single-writer queue with priority lanes, `FakeRig` emulator, transceive event listener |
| `internal/rig` | IC-910 caps + authoritative state engine; the shared `rig.Command` / `rig.Stateful` surface |
| `internal/rigctld` | rigctld wire protocol (tokenizer, dispatcher, RPRT/ERP, Hamlib error mapping) |
| `internal/api` | HTTP REST + WebSocket control plane over `rig.Command` |
| `cmd/radio-ctl` | The daemon: wires transport → engine → both surfaces |
| `cmd/rigctl-golang` | A `rigctl`-compatible CLI client for the wire protocol |
| `cmd/rigctl-live` | A tiny interactive console: live WebSocket view + rigctld command control |

## Design notes

- **Ground truth is Hamlib master** — byte-level CI-V framing, BCD encoding, and the IC-910 mode map are taken from `rigs/icom/ic910.c`, `frame.c`, and `icom_defs.h`. See [docs/DESIGN.md](docs/DESIGN.md).
- **PTT is gated** — live PTT keying goes through a policy gate; run with `--block-ptt` to refuse it entirely (e.g. for a receive-only or monitoring setup).
- **Reads are resilient** — over the 19200-baud half-duplex link, readbacks can transiently fail; the engine falls back to its authoritative cache rather than breaking the UI.

## Development

A Makefile wraps the common tasks:

```bash
make build      # build all three binaries into bin/
make test       # full suite with the race detector
make vet        # static checks
make run-fake   # run the daemon against the built-in emulator
make live       # open the rigctl-live console
```

Or use Go directly:

```bash
go build ./...          # build everything
go test -race ./...     # run the full suite (92+ tests) with the race detector
go vet ./...            # static checks
```

The whole stack is tested against the `FakeRig` emulator, so no radio is needed to develop.

## Status & scope

Phase 1–3 of [docs/PLAN.md](docs/PLAN.md) are implemented: full rigctl command parity, the rigctld wire protocol, and the IC-910H delta features (satellite, bandscope, extended menu, memory manager). See `odd/tasks/ic910-phases-1-2-3.md` for the task ledger.

## License

See repository license. Protocol behavior mirrors Hamlib (LGPL); this codebase is your own to license as you see fit.
