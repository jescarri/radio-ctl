# ADR-0001: Integrate Direwolf as a supervised soft-TNC behind radio-ctl

- Status: **Accepted — implemented 2026-10-02** (rev 3: TX audio over a FIFO; radio-ctl keys, Direwolf has no PTT)
- Date: 2026-10-01 (rev 2, 2026-10-02: scope reduced to 1200 bps; 9600 deferred)
- Related: [ADR-0002 Audio streaming](0002-audio-streaming-webrtc.md),
  [IC-910H audio interface](../hardware/ic910-audio-interface.md)

## Implementation status (2026-10-02)

| Part | Where |
|---|---|
| Supervisor, profiles (`aprs-1200`, `packet-1200`, `sat-1200`), generated config, restart with back-off, log and level parsing | `internal/tnc` (`supervisor.go`, `profile.go`) |
| RX audio: hub tap → loopback UDP | `audio.UDPForwarder`, started per TNC run |
| TX audio: FIFO via the ALSA `file` plugin (or `snd-aloop` with `--tnc-tx-device`) | `internal/tnc/fifo.go`, `audio.LoopbackSource` |
| Keying by radio-ctl (§3, rev 3) | `Service.keyer`, `txarb.ReleaseWhenDrained` |
| AGW client | `internal/tnc/agw` |
| AX.25 codec, APRS parser | `internal/ax25`, `internal/aprs` (oracle: `decode_aprs`) |
| Station DB, tracks, messages (SQLite migration 4) | `internal/store/aprs.go` |
| Messaging (retries 30/60/120 s…, 5 tries, ack/rej/reply-ack, dedup, auto-ack), connected sessions | `internal/tnc/messages.go`, `sessions.go` |
| Bus events `tnc.frame`, `tnc.state`, `tnc.session`, `aprs.station`, `aprs.message`; REST | `internal/api/tnc.go` |
| UI: TNC tab (map, messages, monitor, terminal, log); TNC card on Tracking | `ui/src/components/tnc/`, `PassTNC.svelte` |

Validated (FakeRig only, real Direwolf 1.7) in `internal/tnc/direwolf_test.go`:
- `gen_packets` audio decodes on MAIN (channel 0) and SUB (channel 1), with levels.
- A sent message is keyed by radio-ctl, and `atest` decodes the transmitted audio exactly.
- Acks settle messages, and inbound messages are acked once per copy and stored once.
- With "TNC may transmit" off, nothing is keyed.
- A connected session to a second Direwolf works audio to audio, both directions.

Not done: beacons on a timer, digipeating and IGate (all off by design for now),
APRS symbol images (the map shows the symbol character), and the WA8LMF decode-count
comparison.

## Context## Context

We want a web "TNC mode" for the IC-910H covering:

1. APRS: live map of received stations, objects and weather; send and receive APRS messages with acks.
2. AX.25 packet: a monitor screen of decoded traffic, plus a terminal for connected-mode sessions (BBS, nodes) where we can type and send.
3. Digital satellites: send downlink audio to the modem and key the uplink, with Doppler handled by the existing tracker (`internal/tracker`).
4. TX keys the radio only while the TNC is transmitting.

Constraints from the current system and hardware:

- **radio-ctl already owns the CI-V port.** It exposes a rigctld-compatible server (`--rigctld-addr`, default `:4532`), and every PTT is gated by `--allow-transmit` and `transport.NoTransmitGuard` (`cmd/radio-ctl/main.go`).
- **Only DATA (MAIN) can transmit.** DATA (SUB) is RX-only. In satellite mode the radio receives on MAIN and transmits on SUB (IC-910H manual pp. 9, 12–13, 48).
- The sound card is stereo: **L = MAIN, R = SUB** (see the hardware doc).
- Browser voice (ADR-0002) shares the same TX audio output and the same PTT.
- The project avoids cgo (it uses `modernc.org/sqlite`). The binary is plain Go.

### What Direwolf gives us
Source: [Direwolf User Guide](https://github.com/wb2osz/direwolf/blob/master/doc/User-Guide.pdf), [releases](https://github.com/wb2osz/direwolf/releases), [repo docs](https://github.com/wb2osz/direwolf/tree/master/doc).

- Modems: AFSK 300/1200, G3RUH 9600, 2400 QPSK, 4800 8PSK ([2400/4800 PSK](https://github.com/wb2osz/direwolf/blob/master/doc/2400-4800-PSK-for-APRS-Packet-Radio.pdf)), with FEC through FX.25 ([AX25 + FEC = FX.25](https://github.com/wb2osz/direwolf/blob/master/doc/AX25_plus_FEC_equals_FX25.pdf)) and IL2P. It also decodes DTMF, EAS SAME and AIS (AIS needs a wideband SDR, not the IC-910).
- APRS digipeater, IGate, beacons and APRStt.
- **Stereo use: `ACHANNELS 2` runs two independent radio channels from one card**, left and right (User Guide §9.1).
- **Audio input can be `UDP:port`** (16-bit signed LE) instead of a sound device (User Guide §9.1, "Audio Device selection").
- PTT through rigctld: `PTT RIG 2 host:port` (User Guide §9.2.11). **Not used, see §3 rev 3.**
- Client APIs: **KISS over TCP (8001)** and **AGW (8000)**. The guide says: *"KISS is adequate for APRS which uses only UI frames. If you want to access the connected mode implementation within direwolf, you need to use the AGW network interface."* It allows 3 AGW clients by default.

## Decision

**radio-ctl spawns and supervises a `direwolf` child process, owns its configuration, and is
the only client of Direwolf's AGW port. Direwolf never touches the sound card or the serial port
directly.**

```
                          ┌───────────────────────── radio-ctl ──────────────────────────┐
 UCA20x L/R ──capture──▶  │ audio hub ─┬─ PCM UDP :7355 ──────▶ direwolf (child)          │
                          │            │                          │  ADEVICE UDP:7355 →    │
                          │            │                          │     file:FILE=tx.fifo  │
 UCA20x L  ◀──playback──  │ TX arbiter ◀── keyer ◀── FIFO ◀──────┘  (TX audio, no PTT)    │
                          │     ▲   (keys when audio arrives, unkeys when played out)     │
 CI-V /dev/ttyUSB0 ◀──────│ rig.Rig                                                       │
                          │     ▲                                                        │
                          │ tnc.Client ◀──── AGW 127.0.0.1:8000 ───▶ direwolf            │
                          │     │  frames ─▶ ax25 → aprs → store (SQLite) → Bus → WS/UI  │
                          └─────┴────────────────────────────────────────────────────────┘
```

### 1. Process model — `internal/tnc/supervisor`
- On "TNC on" (REST `PUT /api/v1/tnc {enabled:true, profile:"aprs-1200"}`), radio-ctl renders `direwolf.conf` from a profile into its state dir and runs `direwolf -c <conf> -t 0 -q d`. It restarts the child with backoff if it crashes and stops it with SIGTERM on "TNC off".
- Profiles are plain data (SQLite/YAML): channel modems, callsign, `TXDELAY`/`TXTAIL`, beacons, digipeat and IGate settings (off by default). Examples: `aprs-1200` (ch0 1200 on MAIN, ch1 1200 on SUB for 144.390 dual watch), `packet-1200` and `sat-1200` (ARISS 145.825 and other 1200 bps FM digipeater satellites). All profiles are 1200 bps AFSK (optionally FX.25/IL2P on TX). A `sat-9600` profile is deferred until the 9600 wiring exists (hardware doc §9).
- Direwolf stdout and stderr are parsed into slog, so the "audio level" lines can drive a level meter in the UI.

### 2. Audio — radio-ctl is the hub (details in ADR-0002)
- **RX:** radio-ctl captures the UCA202/222 at 48 kHz stereo and sends raw S16LE PCM to Direwolf over **UDP on 127.0.0.1** (`ADEVICE UDP:7355 file:FILE=tx.fifo`, `ACHANNELS 2`). The same PCM feeds WebRTC, so the browser listener and Direwolf both get the band audio and neither has to own the card.
- **TX (rev 3):** Direwolf 1.7 can only play into an ALSA device. It plays into the ALSA `file` plugin, whose slave is the null device, writing raw stereo into a FIFO in its working directory. That needs no `snd-aloop` and no root. Direwolf truncates device names at about 30 characters, hence the relative path. Each transmission arrives as a burst. radio-ctl forwards it to the card's left output **only while the TNC holds the TX lease**. The `snd-aloop` route is still available (`--tnc-tx-device`).
- Channel 1 (SUB) is receive-only. The generated config gives it no PTT and no beacons or digipeating, and the arbiter drops any ch1 TX audio.

### 3. PTT — radio-ctl keys; Direwolf has no PTT (rev 3)
- **The generated `direwolf.conf` has no PTT line.** Direwolf cannot key anything. A unit test enforces this for every profile.
- **Why not `PTT RIG 2 127.0.0.1:4533` (rev 2)?** On 2026-10-02 the integration tests showed that Direwolf 1.7 with Hamlib 4.6.2 ignored the configured address and connected to Hamlib's default `localhost:4532`. A live radio-ctl was listening there with `--allow-transmit`, so test transmissions keyed the real radio. Letting another process hold a PTT path contradicts "radio-ctl is the only TX authority", so it was removed.
- **Keyer:** when Direwolf's TX audio appears in the FIFO queue, radio-ctl asks the **TX arbiter** (shared with ADR-0002) for the TNC lease. The arbiter grants it only if all of these hold:
  - "TNC may transmit" is on.
  - `--allow-transmit` is set.
  - No voice lease is active.
  - The station callsign is configured.
  - The radio is not already keyed by another client.
  - The current frequency is inside an allowed TX window, if one is configured.
- If any check fails, the queued audio is dropped (never sent late), the reason is logged and published (`tnc.state`), and the UI shows why.
- **Timing:**
  1. CI-V PTT on; wait for the radio's ACK.
  2. Wait a 30 ms switch-over (`KeyUpDelay`). The audio waits in the queue meanwhile, so Direwolf's TXDELAY flags are delayed, not cut.
  3. Play the audio from its first sample.
  4. When the queue is empty, release the lease without holding the rig lock (`ReleaseWhenDrained`). New audio before then keeps the transmitter up.
  5. Release waits until the device buffer has played out, then a 20 ms `TailHold`, then CI-V PTT off, then a PTT read-back.
- **Watchdog:** the data time-out (default 30 s) forces PTT off and drops the rest. The TNC may not key again for 5 s.
- Testing: unit and integration tests use `FakeRig` only, and assert that Direwolf talked to no rigctld. Live keying is done by the operator into a dummy load. The never-PTT-live rule for automated or agent sessions still applies.

### 4. Protocol — AGW, not KISS
- `internal/tnc/agw` is a pure-Go client of the [AGWPE TCP/IP API](https://www.on7lds.net/42/sites/default/files/AGWPEAPI.HTM). It uses:
  - `k` raw-frame monitoring for APRS, maps and the monitor screen.
  - `K` raw-frame send for APRS UI frames.
  - `X` to register our callsign, then `C`, `D`, `d` and `Y` for connected-mode sessions, using Direwolf's AX.25 v2.2 state machine.
  - `R`/`G` for version and port info.
- KISS stays available on 127.0.0.1:8001 so external apps can run alongside radio-ctl, e.g. [Pat](https://github.com/la5nta/pat) for Winlink or [QtTermTCP](https://www.cantab.net/users/john.wiseman/Documents/QtTermTCP.html). Both are bound to loopback only.

### 5. Decoding and features in radio-ctl (pure Go, no cgo)
- `internal/ax25`: frame codec (addresses, digipeater path with H-bits, control/PID). Reference: [AX.25 v2.2](https://www.tapr.org/pub_ax25.html).
- `internal/aprs`: parser for position (uncompressed, compressed, Mic-E), status, objects/items, weather, telemetry and messages/acks/rejs. Reference: [APRS 1.0.1 + updates (wb2osz/aprsspec)](https://github.com/wb2osz/aprsspec). We write our own because a small, fully tested parser is easier to own than any of the thin Go libraries available. Direwolf's own `decode_aprs` output is the oracle in tests.
- **APRS messaging:** outbound queue with message IDs, retries with back-off (30 s, 60 s, 120 s, give up after 5), ack/rej matching, and dedup of inbound duplicates. Every message is persisted in SQLite (`internal/store`).
- **Station DB:** last position, path, symbol, comment, track history with TTL, and which channel (MAIN/SUB) heard it.
- **Events:** new `rig.Event` kinds on the existing `Bus` (`tnc.frame`, `aprs.station`, `aprs.message`, `tnc.session`, `tnc.state`), streamed to the browser over the existing WebSocket (`internal/api/ws.go`). REST covers history queries and sends.

### 6. UI (Svelte, `ui/src/components/tnc/`)
- **APRS map:** [MapLibre GL JS](https://maplibre.org) (or [Leaflet](https://leafletjs.com) if bundle size matters), OSM tiles, and symbols from [hessu/aprs-symbols](https://github.com/hessu/aprs-symbols). It shows tracks, a station popup with raw packet and path, and filters by distance, age and channel.
- **Messages:** threads per callsign, delivery state (queued, sent ×n, acked, rejected), bulletins and group messages.
- **Monitor:** a scrolling decoded-frame log, colour-coded like Direwolf's console, with per-channel filters and raw/decoded toggles.
- **Terminal:** a connected-mode session pane per remote call. "Screen read" shows inbound I-frames as text. A send box writes to the `D` frame.
- **Satellite:** the existing pass/tracking UI gets a "TNC profile" selector, so a pass can start `sat-1200` with Doppler correction from the tracker.

## Alternatives considered

| Option | Why not |
|---|---|
| Direwolf owns the sound card (`ADEVICE plughw:CODEC`) and the serial PTT; radio-ctl only reads KISS | Two processes would contend for the CI-V port, or Direwolf would need RTS/GPIO PTT hardware. Browser voice would have to share the card through dmix/dsnoop, and nothing could stop Direwolf audio mixing into a voice transmission. We would lose the single TX authority. This is the fallback for a first spike only. |
| KISS-only client | Fine for APRS, but connected mode would need our own AX.25 L2 state machine. Direwolf already has one, exposed through AGW (User Guide). |
| Link Direwolf as a library / reimplement modems in Go | Large and risky. Direwolf's demodulators are tuned and well tested ([1200 demod paper](https://github.com/wb2osz/direwolf/blob/master/doc/A-Better-APRS-Packet-Demodulator-Part-1-1200-baud.pdf), [9600 paper](https://github.com/wb2osz/direwolf/blob/master/doc/A-Better-APRS-Packet-Demodulator-Part-2-9600-baud.pdf)). |
| Linux kernel AX.25 stack (`kissattach`, `ax0`) | Needs root/netlink setup and is fragile on desktops. It adds nothing that AGW connected mode doesn't already give us ([Pat AX.25 Linux notes](https://github.com/la5nta/pat/wiki/AX.25-Linux)). |
| UZ7HO Soundmodem | Windows-first. Direwolf is the Linux-native standard. |

## Consequences

- One TX authority: every transmission, whether data, voice or CAT, passes through `rig.Rig` and the arbiter, is logged, and is time-limited.
- One extra runtime dependency: the `direwolf` binary (≥ 1.7 for IL2P, apt `direwolf`). It is checked at startup, and TNC mode is disabled with a clear error if it's missing.
- No kernel module is needed (FIFO). `snd-aloop` remains an option.
- Direwolf 1.7 binds its AGW (and KISS, if enabled) port on every interface. KISS is off by default; firewall the AGW port.
- Latency: CAT PTT plus loopback adds roughly 30–60 ms before audio reaches the radio. Default `TXDELAY 30` (300 ms) covers it. Tune it down later.
- Modes outside Direwolf (PSK31, RTTY, FT8/FT4, SSTV) are not covered. The audio hub design (ADR-0002) lets fldigi or WSJT-X attach to the same loopback later without rewiring.

## Validation plan

1. **Spike:** run Direwolf with `ADEVICE UDP:7355 file:FILE=tx.fifo` + `ACHANNELS 2` and feed it [WA8LMF TNC test CD](https://github.com/wb2osz/direwolf/blob/master/doc/WA8LMF-TNC-Test-CD-Results.pdf) audio as stereo UDP from a Go test harness. The decode count per track should match the published Direwolf results.
2. **Keying:** on FakeRig, assert PTT on/off ordering, drain-before-unkey, watchdog, and refusal while a voice lease is active. Assert also that Direwolf never connects to a rigctld. Done in `internal/txarb` and `internal/tnc`.
3. **AGW:** add a golden-frame test of the codec against Direwolf's `src/agwlib.c` / `tnctest.c` behaviour. Add a connected-mode loopback between two Direwolf instances wired audio-to-audio.
4. **On air (operator only, dummy load first):** do the hardware doc §8 checks, then APRS beacons on 144.390.
