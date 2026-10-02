# radio-ctl usage

[Run](#running-the-daemon) · [Web console](#web-console) · [Satellite tracking](#satellite-tracking) · [Clients](#connecting-clients) · [Presets](#presets-repeaters-and-satellites) ·
[REST API](#rest-api) · [WebSocket](#websocket) · [CLI tools](#cli-tools) · [Safety](#safety) ·
[Troubleshooting](#troubleshooting)

## Running the daemon

```bash
make build
./bin/radio-ctl --device /dev/ttyUSB0 --baud 19200
```

The user needs access to the port (`sudo usermod -aG dialout $USER`, then log in again).
On start radio-ctl reads the radio (frequency, satellite mode), selects the MAIN band
like Hamlib does, reads everything else it can, and prints `radio online`.

| Flag | Default | Meaning |
|---|---|---|
| `--device PATH` | — | CI-V serial port (required unless `--fake-rig`) |
| `--baud N` | 19200 | 300, 1200, 4800, 9600 or 19200 — must match the radio's CI-V baud menu |
| `--civ-addr HEX` | 0x60 | radio CI-V address |
| `--fake-rig` | off | built-in IC-910 emulator (no hardware) |
| `--rigctld-addr` | `:4532` | rigctld listener (empty disables) |
| `--api-addr` | `:8080` | REST/WebSocket/console listener (empty disables) |
| `--vfo` | off | rigctld VFO mode (`rigctld -o`) |
| `--password SECRET` | — | require `\password <md5 of SECRET>` (`rigctld -A`) |
| `--read-only` | off | refuse every frame that is not a query — observe, never change |
| `--allow-transmit` | off | allow PTT, CW and VOX. **Off by default** |
| `--mode-quirk` | off | firmware with FM/RTTY codes swapped (`HAVE_WEIRD_IC910_MODES`) |
| `--db FILE` | `~/.config/radio-ctl/radio-ctl.db` | SQLite database: satellites, repeaters, simplex channels, settings |
| `--presets FILE` | `~/.config/radio-ctl/presets.json` | legacy presets, imported once when the database is first created |
| `--meter-poll D` | 1s | S-meter/squelch polling for the event stream (0 disables) |
| `--sat-sync` | on | keep the SatNOGS catalog (weekly) and CelesTrak orbital elements (12 h) up to date; `--sat-sync=false` never touches the network |
| `--satnogs-url`, `--celestrak-url` | db.satnogs.org, celestrak.org | data sources (mirrors, tests) |
| `--civ-trace` | off | log every CI-V frame |
| `--log-level` | info | debug / info / warn / error |

Both listeners bind all interfaces by default; on a shared network use
`--rigctld-addr 127.0.0.1:4532 --api-addr 127.0.0.1:8080` or `--password`.

## Web console

Open `http://host:8080/`. The console is built into the binary; it talks to the
daemon over the WebSocket and REST API, so it shows every change as it happens,
including tuning on the radio's front panel or from Gpredict/WSJT-X.

- **Radio**: a copy of the IC-910 front panel with MAIN and SUB displays, mode, filter,
  duplex, tone, satellite and band keys, level knobs (drag, scroll or use the arrow
  keys), tuning dials and memory write/recall. Scroll over a digit to tune at that
  place. Click a band to select it.
- **Repeaters**: type an output frequency and radio-ctl proposes the shift and offset
  from the Region 2 band plan (2 m ±600 kHz, 70 cm ±5 MHz, 23 cm −12 MHz). Add a tone,
  then save and tune in one click; *Tune+Mx* also writes a memory channel.
  - *Import CSV* reads columns by header name, in any order: `name`,
    `output_mhz` or `output_hz`, `shift` (`+`/`-`/`none`), `offset_khz` or `offset_hz`,
    `tone_hz`, `tone_mode` (`none`/`tone`/`tsql`), `callsign`, `location`, `notes`.
  - A missing shift or offset comes from the band plan.
- **Satellites**: *My satellites* — add, edit or delete satellites and their
  transponders, star favourites, see or paste orbital elements (TLE).
  - *Set up radio* puts the radio in satellite mode with the nominal frequencies, modes
    and tone; *Track* opens the Tracking page on that transponder.
  - *SatNOGS catalog* — every amateur satellite and transmitter from SatNOGS DB, with
    filters and the **IC-910** quick filter; *+ Add* copies a satellite into my
    satellites (see [Satellite tracking](#satellite-tracking)).
- **Tracking**: world map (satellites, the selected one's footprint and ground track,
  your station, day/night), the *antenna* display — live azimuth and elevation counters
  with compass needle, elevation gauge and rising/setting trend, updated every second
  from the tracker (below the horizon: where and when the satellite rises) — the sky
  plot of the pass, the radio's downlink and uplink as the
  IC-910 display shows them — Doppler corrected — with azimuth, elevation, range and the
  AOS/LOS countdown, the passband tuner, *Track*/*Stop*, and the upcoming passes.
- **Settings**: theme, daemon information, simplex channels and YAML
  export/import (merge or replace).

The theme follows the system dark/light setting; the header button cycles
Auto → dark → light.

Keyboard on the Radio tab (ignored while a form field has focus; `?` shows the list):

| Keys | Action |
|---|---|
| `0-9` `.` `,` | type a frequency: `145.5`, `1455`, `146940`, `4351` (→ 435.1 MHz) |
| `Enter` / `Esc` / `Backspace` | set / cancel / edit the typed frequency |
| `↑` `↓` | tune by the tuning step (`Shift`: ×10) |
| `PgUp` `PgDn` | next / previous band |
| `Tab` | switch MAIN / SUB |
| `M` `N` `D` `T` | next mode, narrow filter, duplex (simplex → − → +), tone (off → T → TSQL) |
| `S` `X` | satellite mode, exchange MAIN/SUB |

**Developing the console** (Node.js 20+; source in `ui/`, Svelte 5 + Vite):

```bash
make run-fake            # daemon with the emulator on :8080
make ui-dev              # http://localhost:5173 with hot reload, proxied to the daemon
make ui-test             # svelte-check, Vitest unit/component tests, Playwright browser tests
make ui                  # build into web/dist, then `make build` embeds it
```

To point the dev server at another daemon, set `RADIO_CTL_API=http://host:8080`.
Playwright starts its own fake-rig daemon on ports 18080/14532 with a throwaway
database, so it never uses the radio. The built `web/dist` is checked in, so building
the Go code does not need Node.js.

## Satellite tracking

Everything runs in the daemon, so tracking continues with the browser closed.

**Data.** Two external sources are mirrored into the database, so prediction and
tracking keep working offline:

- [SatNOGS DB](https://db.satnogs.org) (CC BY-SA 4.0): satellites and every
  transmitter, transceiver and transponder, with frequencies, modes, inversion, drift and
  status. Synced weekly.
- [CelesTrak](https://celestrak.org) GP data: the `amateur` group's two-line element
  sets. Synced every 12 hours. Satellites of yours outside that group are fetched by
  NORAD number, and adding one from the catalog fetches its elements at once.

*⟳ Sync TLEs* (on the Tracking page, the SatNOGS catalog and each satellite's orbital
elements line; `POST /api/v1/catalog/sync?what=tle`) fetches the latest orbital elements
now and shows how old the current ones are; *⟳ Sync all* (Satellites → SatNOGS catalog;
`POST /api/v1/catalog/sync`) refreshes the catalog too. Without network access (`--sat-sync=false`, field use) paste element sets by hand
(*Paste TLE*); YAML exports include them.

**The IC-910 filter** keeps satellites with an alive transmitter whose uplink and
downlink are both on 2 m / 70 cm / 23 cm — on different bands (`duplex`), or a single FM
channel on one band worked half duplex (`simplex`: the ISS APRS digipeater on 145.825).
*+ receive only* adds satellites the radio can only listen to.

**Adding from the catalog** converts each workable, active SatNOGS transmitter to a
transponder: linear transponders become `linear` or `linear_inverting`; FM
transceivers become `fm`; same-band FM channels (APRS digipeaters, the ISS crew
channels) become `simplex`; data modes run over FM (AFSK/FSK/GMSK) or USB (BPSK).
Channels the IC-910 can only listen to — CW beacons, telemetry —
become receive-only `beacon` channels after them (CW beacons first, data last), each on
the receiver that already covers its band in the duplex setup, so switching needs no
band swap. A listen-only channel on a frequency and mode already listed is dropped (the
ISS's 145.800 FM appears once). Satellites with only such channels can be added too
(*+ Add (listen)*).

SatNOGS-sourced satellites are re-derived from the stored catalog at every start-up
(offline) and after every catalog sync, so they always carry every channel. The starter
satellites (ISS, SO-50, RS-44, AO-7) follow SatNOGS too; in databases created before
that, starter entries you never edited are adopted automatically. A satellite you
entered or edited by hand is left alone — the Tracking page shows *SatNOGS lists N more
channels* with an *Import* button (or use *Update* in the catalog); importing keeps its
name, favourite and the tones you set.
SatNOGS's recorded downlink drift is applied (SO-50: 436.795 → 436.793 MHz).

**CTCSS tones.** SatNOGS has no tone field, so the tone is read from the transmitter's
description ("CTCSS 67.0 Hz", "(PL 88.5Hz)", "67.0 PL"); "no CTCSS" is recorded as *no
tone needed*. Many descriptions say nothing (PO-101's is just "FM VOICE"), so every
transponder records where its tone came from (`tone_source`: `satnogs`, `manual`, or
absent = unknown). The Tracking page shows the uplink tone in its own panel — the tone,
its source (with the SatNOGS text), a warning for FM satellites whose tone is unknown, a
selector to set it, and, while tracking, whether the radio's uplink band really has it.
Setting a tone by hand marks the satellite *edited*, so syncs keep your value. Such
satellites are marked *SatNOGS* and follow later catalog syncs; once you edit one it
becomes *SatNOGS · edited* and syncs leave it alone. *Update* re-imports it.

**Station.** Tracking → ⌂ sets your location: *Use my location* (the browser's
location service — browsers only offer it to https:// pages and http://localhost, so
open the console via localhost on the daemon's machine), a Maidenhead grid square, typed
coordinates, or *Pick on the map*. The minimum elevation hides low passes.

**Passes** are predicted with SGP4 (github.com/akhenakh/sgp4), checked against the
official Vallado implementation to within 1 m (reference vectors), 0.02° in look angles,
2 m/s in range rate and 2 s in AOS/LOS. Deep-space orbits (period ≥ 225 min, e.g.
QO-100) need SDP4 and are not predicted.

**Channels.** The Tracking page shows every channel of the selected satellite as a card
— SSB linear transponders, FM, beacons, telemetry — with its frequencies, modes and
whether it transmits. Click a card or press its number (1–9; arrow keys move between
cards) to switch; while tracking, the radio is re-set up for the new channel at once.
A beacon is receive only: just the downlink receiver is tuned and Doppler-corrected,
satellite mode and the other receiver are left alone, and nothing is ever transmitted.
A `simplex` channel (APRS digipeater) uses one receiver out of satellite mode: it
receives on the Doppler-corrected downlink and transmits through the duplex offset,
which the tracker keeps on the Doppler-corrected uplink (the shift flips at TCA). Stopping
or switching away turns the duplex off again.

**Tracking** (*▶ Track*, or `POST /api/v1/tracking`):

1. The radio is set up once: satellite mode, uplink/downlink modes, the uplink tone.
2. Every second the downlink receiver and the uplink are set to the Doppler-corrected
   frequencies. A frequency is only sent when it moved by 10 Hz (SSB/CW) or 100 Hz
   (FM), keeping the CI-V bus quiet.
3. Below the horizon the radio waits on the AOS Doppler, so the first words are heard;
   at LOS the session ends (untick *stop at LOS* to wait for the next pass).
4. Tune the downlink on the radio, in the Radio tab, with the tracking page's tuning
   dial, slider or from another program: the tracker follows, and on a linear
   transponder the uplink moves with it (the opposite way when inverting). On a linear
   transponder turning the *uplink* (TX) dial works too: the downlink follows. Both
   receivers are read back over CAT every second, so the front-panel dials are followed
   whether or not CI-V transceive reports them. On FM the downlink can be moved up to
   ±20 kHz to compensate drift. *⟲ Sync* (`POST /api/v1/tracking/sync`) puts the
   session back in the middle of the passband (FM: on the nominal frequency), re-sends
   both frequencies and resumes a paused session.
5. If another program changes an FM *uplink*, tracking pauses instead of fighting it —
   don't run Gpredict's Doppler and the built-in tracker at once. *Resume* (or *Sync*)
   takes the radio back.
6. Switching channel while tracking (click a card or press its number) hot-swaps it:
   the radio is set up for the new channel at once and tracking carries on.

The tracker only changes frequencies (and applies the setup in step 1) through the rig
layer and its transmit interlocks: **it never keys the transmitter.** With
`--read-only` it runs as a simulation: everything is computed and shown, nothing is
sent.

## Connecting clients

Anything that speaks to `rigctld` works; select **Hamlib NET rigctl (model 2)** with
address `host:4532`.

- **Gpredict** (satellites; or use the built-in [tracker](#satellite-tracking), not
  both at once): Radios → add, host `localhost`, port `4532`, type
  *Duplex TRX*, VFO Up **Sub**, VFO Down **Main**. Gpredict's split request turns the
  IC-910's satellite mode on, after which Main/Sub address the two receivers (see
  [COMMANDS.md](COMMANDS.md)). Apply a satellite preset first to set modes and tones.
- **WSJT-X / JTDX**: Radio *Hamlib NET rigctl*, Network server `localhost:4532`, PTT
  method *VOX* or hardware — **CAT PTT is refused unless the daemon runs with
  `--allow-transmit`**.
- **fldigi**: Hamlib → NET rigctl, device `localhost:4532`.
- **Hamlib CLI**: `rigctl -m 2 -r localhost:4532 f m l STRENGTH`.

## Data: satellites, repeaters, simplex (SQLite + YAML)

Everything you store lives in one SQLite file (`--db`). A new database starts with ISS,
SO-50, RS-44, AO-7, the commissioning repeater and the 2 m / 70 cm calling
frequencies (or, on first start, the contents of an existing `presets.json`).

```bash
curl -s localhost:8080/api/v1/export > backup.yaml                          # backup
curl -s -X POST --data-binary @backup.yaml 'localhost:8080/api/v1/import?mode=merge'
curl -s -X POST localhost:8080/api/v1/satellites -d '{"name":"PO-101","norad_id":43678,
  "transponders":[{"name":"FM","uplink_low_hz":437500000,"downlink_low_hz":145900000,"tone_hz":141.3}]}'
curl -s -X POST localhost:8080/api/v1/repeaters -d '{"name":"W6ABC","output_hz":147120000,"tone_hz":100}'
```

A transponder is `fm` (single frequencies), `linear` or `linear_inverting` (passbands:
`uplink_low_hz`/`uplink_high_hz`, `downlink_low_hz`/`downlink_high_hz`). YAML uses the
same field names as JSON; entries are matched by name on import.

## Presets: repeaters and satellites

Presets are a single list over the stored data: every repeater and simplex channel,
and every satellite transponder (named after the satellite, or `RS-44 (Linear)` when it
has several), applied atomically so no other client can interleave. Creating a preset
creates the matching repeater, simplex channel or satellite. Check current satellite
frequencies with AMSAT before a pass.

```bash
curl -s localhost:8080/api/v1/presets | jq '.[].name'
curl -s -X POST localhost:8080/api/v1/presets/SO-50/apply | jq .steps

# Repeater: output frequency, shift, offset, tone mode (none | tone | tsql)
curl -s -X PUT localhost:8080/api/v1/presets/club -d '{
  "name": "club", "kind": "repeater", "description": "Club repeater",
  "repeater": {"output_hz": 147120000, "shift": "+", "offset_hz": 600000,
               "tone_mode": "tone", "tone_hz": 100.0, "band": "Main", "memory": 12}}'

# Satellite: uplink/downlink on different bands; satellite mode is switched on
curl -s -X PUT localhost:8080/api/v1/presets/AO-7B -d '{
  "name": "AO-7B", "kind": "satellite",
  "satellite": {"uplink_hz": 432150000, "uplink_mode": "LSB",
                "downlink_hz": 145950000, "downlink_mode": "USB", "inverting": true}}'

# Simplex
curl -s -X PUT localhost:8080/api/v1/presets/uhf-simplex -d '{
  "name": "uhf-simplex", "kind": "simplex", "simplex": {"freq_hz": 446000000, "mode": "FM"}}'
```

Repeater presets leave satellite mode, select the band, set frequency, FM, duplex
direction and offset, tone and tone squelch, and optionally store the result in a memory
channel. Satellite presets switch satellite mode on and program uplink (SUB by default)
and downlink (MAIN). If your radio shows the TX indicator on the MAIN band in satellite
mode, set `"uplink_band": "Main"`. The file (`--presets`) can be edited by hand; it is
validated at start-up.

## REST API

JSON in and out. Errors are `{"error", "code", "hamlib"}` with HTTP 400 (bad argument),
409 (the radio or the transmit interlock refused), 501 (not available on the IC-910),
504 (radio timeout). VFO fields accept `VFOA VFOB Main Sub MainA MainB SubA SubB MEM`;
omitted = current VFO. Main/Sub always mean the two receivers.

| Method & path | Body / query | Purpose |
|---|---|---|
| `GET /api/v1/info`, `/caps` | | daemon, safety flags; capabilities & limits |
| `GET /api/v1/state` | `?refresh=true` | cached state; refresh re-reads the radio |
| `GET/PUT /api/v1/vfo` | `{"vfo":"Sub"}` | selected VFO |
| `GET/PUT /api/v1/freq` | `?vfo=` / `{"vfo","hz"}` | frequency |
| `GET/PUT /api/v1/mode` | `{"vfo","mode","width_hz"}` | mode (LSB USB CW FM); width omitted = normal |
| `GET /api/v1/levels`, `GET/PUT /api/v1/levels/{name}` | `{"value":0.5}` | AF RF SQL NR RFPOWER MICGAIN COMP VOXGAIN ANTIVOX (0-1), IF KEYSPD CWPITCH VOXDELAY ATT PREAMP |
| `GET /api/v1/funcs`, `GET/PUT /api/v1/funcs/{name}` | `{"on":true}` | NB NR ANF AFC COMP TONE TSQL FBKIN VOX SATMODE SCOPE |
| `GET /api/v1/meters` | | S-meter (dB, raw, S-units), squelch |
| `GET/PUT /api/v1/split` | `{"on","tx_vfo","tx_hz","tx_mode"}` | split (Main/Sub → satellite mode) |
| `GET/PUT /api/v1/repeater` | `{"shift","offset_hz","tone_mode","tone_hz","tsql_hz"}` | repeater settings |
| `GET/PUT /api/v1/tuning-step` | `{"hz":12500}` | tuning step |
| `GET/PUT /api/v1/agc` | `{"value":"SLOW"}` | AGC |
| `GET/PUT /api/v1/rit` | `{"select":"on"}` | RIT switch (off/on/subdial) |
| `GET/PUT /api/v1/ptt` | `{"on":true}` | PTT (PUT refused unless `--allow-transmit`) |
| `PUT /api/v1/memory/select` | `{"channel":12}` | select memory channel |
| `PUT /api/v1/memory/{ch}` | | store current VFO in channel |
| `POST /api/v1/memory/{ch}/recall` | | copy channel to VFO |
| `DELETE /api/v1/memory/{ch}?confirm=true` | | clear channel |
| `POST /api/v1/vfo-op`, `/scan` | `{"op":"XCHG"}` / `{"op":"MEM"}` | VFO/memory ops, memory scan |
| `GET/PUT /api/v1/satellite` | satellite preset body | satellite state / ad-hoc setup |
| `GET /api/v1/presets`, `GET/PUT/DELETE /api/v1/presets/{name}`, `POST …/{name}/apply` | | presets |
| `POST /api/v1/civ` | `{"frame":"FE FE 60 E0 03 FD"}` | raw CI-V (interlocks apply) |
| `GET/POST /api/v1/satellites`, `GET/PUT/DELETE /api/v1/satellites/{id}` | satellite with `transponders` | satellite catalog (PUT replaces, transponder IDs are kept) |
| `POST /api/v1/satellites/{id}/transponders`, `PUT/DELETE …/transponders/{tid}` | transponder | edit one transponder |
| `POST /api/v1/satellites/{id}/transponders/{tid}/apply` | `{"downlink_hz":145950000}` (optional) | satellite mode + both receivers; linear passbands move the uplink with the downlink (inverted for inverting transponders); omitted = centre |
| `GET/POST /api/v1/repeaters`, `GET/PUT/DELETE /api/v1/repeaters/{id}`, `POST …/{id}/apply` | repeater; apply takes `{"memory_channel":9}` | repeaters; shift/offset default from the band plan |
| `GET /api/v1/repeaters/suggest?output_hz=` | | band-plan shift/offset for quick entry |
| `GET/POST /api/v1/simplex`, `GET/PUT/DELETE /api/v1/simplex/{id}`, `POST …/{id}/apply` | simplex channel | simplex channels |
| `GET/PUT /api/v1/settings` | JSON object (`null` deletes a key) | UI settings |
| `PUT /api/v1/satellites/{id}/favorite` | `{"favorite":true}` | star a satellite |
| `GET/PUT /api/v1/station` | `{"lat","lon","alt_m","min_el"}` or `{"grid":"EK09kk"}` | station location (409 `ENOSTATION` when unset) |
| `GET /api/v1/catalog` | `?q= ic910=1 rx=1 alive=1 status= type= mode=fm\|ssb\|cw\|data band=2m has_tle=1 mine=1 limit= offset=` | SatNOGS catalog, filtered |
| `GET /api/v1/catalog/{norad}`, `GET /api/v1/catalog/status` | | one satellite; mirror counts and last syncs |
| `GET /api/v1/catalog/{norad}/channels` | | the channels adding it from SatNOGS would give (preview, nothing stored) |
| `POST /api/v1/catalog/sync` | `?what=all\|catalog\|tle` | refresh now (502 when the source fails; data kept) |
| `POST /api/v1/catalog/{norad}/add` | `?replace=1` | copy into my satellites (409 `EEXIST` unless replace) |
| `GET/DELETE /api/v1/tle/{norad}`, `PUT /api/v1/tle` | TLE text or `{"tle":"…"}` | orbital elements |
| `GET /api/v1/passes` | `?hours=24 min_el= norad=1,2 favorites=1` | predicted passes of my satellites, soonest first |
| `GET /api/v1/positions` | `?norad=` | where my satellites are now (sub-point, az/el, footprint) |
| `GET /api/v1/orbit/{norad}` | `?t=RFC3339` | look angles, next pass, Doppler per transponder |
| `GET /api/v1/orbit/{norad}/track` | `?pass=1` or `?from= to= step=30s` | ground track (one orbit) or the pass's sky track |
| `GET/POST/PUT/DELETE /api/v1/tracking`, `POST /api/v1/tracking/resume`, `POST /api/v1/tracking/sync` | start `{"satellite_id","transponder_id","downlink_hz","stop_at_los"}` (while tracking: hot-swaps the channel); tune `{"downlink_hz"}`; sync re-centres the passband / nominal FM and resumes | Doppler tracker |
| `GET /api/v1/export` | `?format=json` | YAML (or JSON) backup of everything |
| `POST /api/v1/import` | YAML/JSON body, `?mode=merge` (default) or `replace` | restore; all-or-nothing, errors name the bad entry |

## WebSocket

`ws://host:8080/ws`. On connect the server sends
`{"type":"hello","data":{"info":{…},"state":{…}}}`, then an
`{"type":"event","data":{…}}` for every change — from rigctld clients, the API, or the
radio's front panel (`"source":"radio"`, needs CI-V transceive enabled in the radio's
menu) — plus S-meter/squelch events at `--meter-poll`. Event kinds: `freq mode vfo
level func meter squelch split repeater tone memory satellite preset ptt catalog`.
While a tracking session runs, `{"type":"tracking","data":{…}}` (the
`GET /api/v1/tracking` body) arrives every second; the hello carries it too.

Any REST call can be made over the socket:

```json
→ {"type":"request","id":1,"method":"PUT","path":"/api/v1/freq","body":{"vfo":"Main","hz":145500000}}
← {"type":"response","id":1,"status":200,"body":{"vfo":"Main","hz":145500000}}
```

`{"type":"ping"}` → `{"type":"pong"}`. The browser console at `http://host:8080/` uses
only this socket.

## CLI tools

- `rigctl-golang` — rigctl syntax against any rigctld:
  `./bin/rigctl-golang -r localhost:4532 F 145500000 M USB f m l STRENGTH`.
  `M USB` fills the passband with 0; `-` reads commands from stdin; `-o` for VFO mode.
- `rigctl-live` — interactive: type rigctl commands, watch the live event stream.
- `civ-guard` — read-only CI-V firewall for testing *any* CAT program on the real radio
  safely: `./bin/civ-guard -device /dev/ttyUSB0 -link /tmp/ic910-ro -log guard.log`, then
  point the program at `/tmp/ic910-ro`. Only queries are forwarded; everything else
  (including PTT) gets a local NAK and a `BLOCK` log line.

## Safety

- Transmit (PTT, CW, VOX on, raw PTT/CW frames) is refused unless `--allow-transmit`;
  the refusal happens before a frame is built and again in the transport.
- `--read-only` refuses every non-query frame in the transport; the satellite tracker
  then only simulates.
- The satellite tracker changes frequencies only and never keys the transmitter.
- Clearing a memory needs `?confirm=true`.

## Troubleshooting

| Symptom | Check |
|---|---|
| `radio not answering` at start | baud matches the radio's CI-V menu; CI-V address; cable; `--civ-trace` |
| a command returns `-9` / HTTP 409 | the radio NAK'd it: not available on the IC-910 (see [COMMISSIONING.md](COMMISSIONING.md)) or out of band |
| front-panel changes not pushed | enable CI-V Transceive in the radio's set mode |
| client hangs after a get | the client expects `RPRT 0` after gets (non-Hamlib behaviour); use ERP (`+f`) |
| Main/Sub mix-up in a rigctld client | outside satellite mode Main/Sub mean VFO A/B (Hamlib semantics); use MainA/SubA to force bands |
