# radio-ctl — usage guide

How to build, run, and drive the IC-910 control daemon. Read top to bottom for a
first run; use the section index below to jump straight to what you need.

**Index:** [Build](#building) · [Run the daemon](#running-the-daemon) ·
[CLI client](#cli-client-rigctl-golang) · [HTTP API](#http-api) ·
[WebSocket stream](#websocket-event-stream) · [Real radio hookup](#real-radio-hookup) ·
[Safety](#safety-notes) · [Troubleshooting](#troubleshooting)

---

## Building

Requires **Go 1.24+** and (for real-radio use) access to the serial device.

```bash
go build -o bin/radio-ctl ./cmd/radio-ctl      # the daemon
go build -o bin/rigctl-golang ./cmd/rigctl-golang   # the CLI client
```

Verify:

```bash
./bin/radio-ctl --version
./bin/rigctl-golang --version
```

Or use the Makefile:

```bash
make build      # builds radio-ctl, rigctl-golang, and rigctl-live into bin/
make test       # full suite with the race detector
make run-fake   # daemon against the emulator (no radio)
make run DEVICE=/dev/ttyUSB0 BAUD=19200   # daemon against a real radio
```

---

## Running the daemon

The daemon wires one CI-V writer to one state engine and exposes it on two
surfaces at once: **rigctld** (TCP) and **HTTP/WS**.

### Without hardware (emulator)

```bash
./bin/radio-ctl --fake-rig
```

This uses the built-in IC-910 `FakeRig` — no radio, no serial port. Ideal for
developing a UI or trying the protocol. It listens on the default addresses
(`:4532` and `:8080`).

### With a real IC-910

```bash
./bin/radio-ctl --device /dev/ttyUSB0 --baud 19200
```

### All flags

| Flag | Default | Meaning |
|------|---------|---------|
| `--fake-rig` | off | Use the built-in IC-910 emulator instead of a real radio |
| `--device PATH` | — | Serial device (e.g. `/dev/ttyUSB0`). Required unless `--fake-rig` |
| `--baud N` | `19200` | Serial baud rate (IC-910 default) |
| `--rigctld-addr HOST:PORT` | `:4532` | rigctld wire-protocol listen address |
| `--api-addr HOST:PORT` | `:8080` | HTTP + WebSocket listen address |
| `--legacy-responses` | off | Emit Hamlib 4.x `OK`/`ERR` instead of modern `RPRT <code>` |
| `--meter-poll DURATION` | off | Background meter poll interval (e.g. `1s`); streams to WebSocket clients |
| `--block-ptt` | off | Refuse live PTT keying entirely (receive-only / monitoring setups) |
| `--version` | — | Print version and exit |

Example — pin to localhost, legacy responses, 1 s meter polling:

```bash
./bin/radio-ctl --device /dev/ttyUSB0 \
    --rigctld-addr 127.0.0.1:4532 --api-addr 127.0.0.1:8080 \
    --legacy-responses --meter-poll 1s
```

The daemon runs until it receives `SIGINT`/`SIGTERM`, then shuts down cleanly.

---

## CLI client (`rigctl-golang`)

A `rigctl`-compatible client for the wire protocol. It speaks both the short
single-letter commands and the long names, and accepts several commands per
invocation (sent in order).

### Options

| Option | Meaning |
|--------|---------|
| `-r, --rig-file HOST:PORT` | rigctld endpoint (default `localhost:4532`) |
| `--timeout MS` | Per-command timeout (default `5000`) |
| `-m, --model ID` | Radio model number (informational; server is IC-910) |
| `-s, --serial-speed N` | Serial speed (ignored for TCP endpoints) |
| `-c, --civaddr ID` | CI-V address (informational) |
| `-v / -q` | Verbose / quiet |
| `-` | Read commands from standard input |

### Common commands

| Command | Long form | Meaning |
|---------|-----------|---------|
| `f` / `F <hz>` | `get_freq` / `set_freq` | Read / set frequency (Hz) |
| `m` / `M <mode> [pb]` | `get_mode` / `set_mode` | Read / set mode (`LSB USB CW FM`) + optional passband |
| `v` / `V [vfo]` | `get_vfo` / `set_vfo` | Active VFO (`MAIN SUB A B`) |
| `i` / `I <hz>` | `get_rit` / `set_rit` | RIT offset (Hz) |
| `x` / `X <hz> [mode]` | `get_xit` / `set_xit` | XIT offset (Hz) |
| `s` / `S <meter> [val]` | `get_level`/`set_level` family | Meters & levels (`SQL SWR ALC COMP …`) |
| `a` / `A <db>` | `get_att` / `set_att` | Attenuation |
| `n` / `N <hz>` | `get_ctcss_tone` / `set_ctcss_tone` | CTCSS tone (Hz) |
| `d` / `D <code>` | `get_dcs_code` / `set_dcs_code` | DCS code |
| `j` / `J <n>` | `get_mem` / `set_mem` | Memory channel |
| `t <0\|1>` / `T <0\|1>` | `get_dcd` / `set_ptt` | Data-carrier detect / PTT keying |
| `z` / `Z <hz>` | `get_ts` / `set_ts` | Tuning step |
| `*` | `reset` | Reset the rig |

Responses are `RPRT 0` (success) or `RPRT <negative>` / `ERR` (failure), matching
upstream rigctld. With `--legacy-responses` on the daemon you'll see `OK`/`ERR`.

### Examples

```bash
./bin/rigctl-golang f                          # → 145000000
./bin/rigctl-golang F 435000000                # set 435 MHz      → RPRT 0
./bin/rigctl-golang M USB                      # set mode USB     → RPRT 0
./bin/rigctl-golang F 145000000 M USB v MAIN   # several at once
./bin/rigctl-golang get_freq get_mode          # long names work too
```

---

## Live console (`rigctl-live`)

A tiny interactive console that uses **both** surfaces at once: a live view over
the WebSocket (state + events pushed from any client) and command control over
rigctld. Great for hands-on monitoring while you drive the radio.

```bash
./bin/radio-ctl --fake-rig &        # or your real-radio invocation
./bin/rigctl-live -ws ws://localhost:8080/ws -rig localhost:4532
```

At the prompt, type rigctl commands (`f`, `F 145000000 M USB`, `T 1`, …) and see
responses prefixed `[rig]`; state changes and meter events stream in prefixed
`[ws]`. `help` lists commands; `quit` (or Ctrl-D) exits. It also works with piped
stdin for scripting:

```bash
printf 'f\nF 145000000\nm\n' | ./bin/rigctl-live -rig localhost:4532
```

---

## HTTP API

Base URL: `http://localhost:8080` (or your `--api-addr`). JSON in, JSON out.

| Method & path | Purpose |
|---------------|---------|
| `GET /healthz` | Liveness probe |
| `GET /api/v1/state` | Full authoritative state snapshot |
| `GET` / `POST /api/v1/freq` | Read / set frequency |
| `GET` / `POST /api/v1/mode` | Read / set mode + passband |
| `POST /api/v1/ptt` | Key PTT on/off |
| `GET /api/v1/dcd` | Data-carrier detect |
| `GET /api/v1/meters` | S/SWR/ALC/COMP readings |
| `GET` / `POST /api/v1/mem` | Read / select memory channel |
| `GET` / `POST /api/v1/satellite` | Satellite uplink/downlink pairing |
| `GET` / `POST /api/v1/bandscope` | Bandscope panel on/off + sweep interval |
| `GET` / `POST` / `DELETE /api/v1/memory` | List / import / clear memory channels |

### Examples

```bash
# Full state
curl -s localhost:8080/api/v1/state
# → {"vfo":"MAIN","freq_hz":145000000,"mode":"USB","passband":-1,
#    "meters":{"s_meter_sql":0,"swr":0,"alc":0,"comp":0}, ...}

# Set frequency (Hz)
curl -s -X POST localhost:8080/api/v1/freq -d '{"hz":435000000}'

# Set mode
curl -s -X POST localhost:8080/api/v1/mode -d '{"mode":"USB"}'

# Key PTT (gated by the daemon's PTT policy)
curl -s -X POST localhost:8080/api/v1/ptt -d '{"on":true}'

# Meters
curl -s localhost:8080/api/v1/meters
# → {"s_meter_sql":1,"swr":0,"alc":0,"comp":0}

# Import memory channels (JSON array)
curl -s -X POST localhost:8080/api/v1/memory \
     -d '[{"channel":3,"freq_hz":145230000,"mode":"USB"}]'

# Clear a channel — confirmation required
curl -s -X DELETE "localhost:8080/api/v1/memory?channel=3&confirm=true"
```

Request bodies use the field names shown above (`hz`, `mode`, `on`, `mem`,
`downlink_hz`/`uplink_hz`, etc.). Errors return a non-2xx status with an
`{"error": "..."}` body.

---

## WebSocket event stream

Connect to `ws://localhost:8080/ws`. On connect you receive an initial **state
hello** (the current snapshot), then a live stream of events as the radio state
changes — state changes, PTT, DCD, and (when `--meter-poll` is on) meter updates.

Minimal client (Node.js):

```js
const ws = new WebSocket("ws://localhost:8080/ws");
ws.onmessage = (e) => console.log(JSON.parse(e.data));
```

Because the daemon shares one state engine across all surfaces, a change made by
a rigctl client (or Gpredict) is pushed to every connected WebSocket client.

---

## Real radio hookup

1. **Cable** — ICOM 8-pin DIN CAT lead from the IC-910 to an FTDI USB-serial
   adapter on the machine running `radio-ctl`.
2. **Baud rate** — match both sides; the IC-910 default is **19200**. Set the
   radio's CI-V address (default `0x60`) to match.
3. **Permissions** — you need read/write on the serial device. On Linux, add
   your user to the `dialout` group (`sudo usermod -aG dialout $USER`, then
   re-login), or run with appropriate privileges.
4. **Verify** — start the daemon and do a read-only check:

   ```bash
   ./bin/radio-ctl --device /dev/ttyUSB0 --baud 19200 &
   ./bin/rigctl-golang f        # should return the radio's current frequency
   ./bin/rigctl-golang m        # should return the current mode
   ```

> **Note:** this daemon and a Hamlib `rigctld` must not both drive the same
> serial port at once — pick one owner of the CAT link.

---

## Safety notes

- **PTT is gated.** Live PTT keying goes through a policy gate. Run with
  `--block-ptt` to refuse it entirely (recommended for receive-only or
  monitoring setups). Even when allowed, treat PTT as a deliberate action — it
  transmits RF.
- **Memory clears are destructive.** The HTTP `DELETE /api/v1/memory` endpoint
  requires an explicit `confirm=true`; without it the request is rejected.
- **Reads self-heal.** Over the half-duplex link, readbacks can transiently
  fail; the engine falls back to its last-known cache instead of erroring, so a
  flaky wire doesn't break a connected UI.

---

## Troubleshooting

| Symptom | Likely cause / fix |
|---------|--------------------|
| `open /dev/ttyUSB0: ... permission denied` | Add your user to the `dialout` group and re-login |
| `no response from radio` | Wrong baud rate or CI-V address; check the cable and that no other CAT client owns the port |
| Client can't connect on `:4532` | Daemon not running, or a different `--rigctld-addr`; confirm with `ss -ltnp \| grep 4532` |
| Commands return `RPRT <negative>` | The rig NAK'd the command — check the argument range for that command |
| Meter values look stale | Enable `--meter-poll` (e.g. `1s`) to stream fresh readings over WebSocket |

To inspect raw CI-V traffic on the wire, set `RADIO_CTL_CIV_DEBUG=1` when
running the daemon — it dumps each TX/RX frame.
