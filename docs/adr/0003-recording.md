# ADR-0003: Server-side audio recording for satellite passes and all operating modes

- Status: **Proposed**
- Date: 2026-10-02
- Related: [ADR-0001 Direwolf integration](0001-direwolf-integration.md),
  [ADR-0002 Audio streaming](0002-audio-streaming-webrtc.md),
  [IC-910H audio interface](../hardware/ic910-audio-interface.md)

## Implementation status (2026-10-02): plumbing in place, recorder not yet

Ready for `internal/recorder`:
- **Source:** `hub.Subscribe("recorder", 1000, true)` gives a bounded tap (10 s at
  depth 1000) of raw, ungated blocks. `Block.RX` holds MAIN/SUB interleaved; `Block.TX`
  holds the mono DATA IN audio of the latest playback period (channel 3). `Block.Seq`
  gaps mark overruns, `Tap.Dropped()` counts them, and the hub never blocks on the tap.
- **Squelch for band monitors:** `band_squelch` events on the `rig.Bus` (`VFO` =
  Main/Sub, `On`, `Source` = software|ftdi), and `Block.Open` per band. Satellite mode
  is in `audio.Status.SatMode`, for auto-pausing monitors.
- **PTT intervals:** `ptt` and `tx` (arbiter grant/release) events on the bus.

Not yet: the recorder itself (FLAC/WAV writers, `.partial` recovery, rotation,
retention), the pass scheduler, the migrations, the API and the UI.

## Context

We want to record radio audio:

- **Satellite passes**, including unattended ones. Use cases: reviewing a QSO, hearing your own downlink against your uplink, re-decoding packets that were missed live, and building a pass archive.
- **Any mode, on demand.** A record button for repeater, simplex or SSB work.
- **Monitoring.** One clip per transmission on a band, like a scanner logger.

ADR-0002 already makes radio-ctl the **audio hub**. It owns the sound card and fans the captured 48 kHz stereo audio out to Direwolf, WebRTC and the level meter. It also sees every TX sample going to the radio. A recorder is one more output of that fan-out, so it needs no new hardware and no extra audio device.

Existing pieces to reuse:

- `internal/tracker`: session states `waiting` (parked `PreAOS` = 2 min before AOS), `tracking` and `ended` (LOS), each pushed via `SetOnUpdate(func(Status))`. `Status` carries the satellite, NORAD ID, pass AOS/TCA/LOS, look angles, and the Doppler-corrected uplink/downlink.
- The `rig.Bus` events: PTT, squelch (the FTDI CTS/DSR lines, hardware doc §4), frequency/mode, and the `tnc.frame`/`aprs.*` events from ADR-0001.
- `internal/store`: SQLite with ordered `migrations` and `PRAGMA user_version`.

**Gap:** a tracking session currently starts only when a user starts it. Unattended pass recording needs a small pass scheduler.

## Decision

### 1. Recorder: `internal/recorder`

- **Source:** taps the hub **before** the software squelch gate and the Opus encoder. It records raw PCM, so recordings stay lossless and can be re-decoded.
- **Channels (3, interleaved):**

  | Ch | Content |
  |---|---|
  | 1 | MAIN RX (left input) |
  | 2 | SUB RX (right input) |
  | 3 | TX audio as sent to DATA IN (silence when not keyed) |

  Channel 3 lets the operator compare their uplink against their own downlink in satellite mode. Its PTT intervals are in the metadata.
- **Format:**
  - **FLAC, 48 kHz / 16-bit**, written with the pure-Go [mewkiz/flac](https://github.com/mewkiz/flac) encoder. It is lossless and about half the size of WAV, and it keeps the build cgo-free.
  - Fallback: **WAV** via [go-audio/wav](https://github.com/go-audio/wav), if the FLAC encoder proves too slow or immature. Both are behind a `Writer` interface.
  - Sizes: WAV is about 17 MB/min (3 ch); FLAC is typically about 6–9 MB/min on radio audio. A 10-minute pass is under 100 MB.
- **Real-time safety:**
  - The hub never blocks on disk. The recorder reads from a bounded ring buffer (about 10 s), and a separate goroutine encodes and writes.
  - On overflow the recorder writes silence and logs an `overrun` marker into the metadata. The audio path never stalls.
- **Crash safety:**
  - Files are written as `*.partial` and renamed on close.
  - At startup, radio-ctl finalizes any leftover `.partial` file, repairing the WAV header or the FLAC STREAMINFO, and marks it `incomplete`.

### 2. Triggers

| Trigger | Start | Stop | Output |
|---|---|---|---|
| **Pass (auto)** | Tracker session with `record: true` reaches AOS − `preroll` (default 30 s) | `ended` (LOS) + `postroll` (default 30 s), or the session is stopped | One 3-channel file per pass |
| **Manual** | `POST /api/v1/recordings` | `DELETE /api/v1/recordings/active`, or `max_duration` (default 2 h) | One 3-channel file per recording |
| **Band monitor** | Operator enables monitoring for a band (MAIN and/or SUB) | Operator disables it | **One rolling mono file per band.** Audio is written only while that band's squelch is open; the file is **paused** while it is closed. |

- The pass trigger subscribes to tracker `Status` updates. It needs no changes to the tracker's control logic.
- Only one pass or manual recording can be active at a time. Band monitors run alongside it.
- **Size rotation applies to every recording type:** when a file reaches `--rec-rotate-mb` (**default 200 MB**), it is closed and a new part is opened (see §2.1).

#### 2.1 Band monitor: one rolling file per band, pause/resume on squelch

Monitoring a band must not produce thousands of files. Each monitored band has **one open file**. Squelch drives a pause/resume state machine on it:

```
            squelch opens                       squelch closed for `hang` (2 s)
  PAUSED ───────────────────────▶ RECORDING ───────────────────────────────▶ PAUSED
    ▲  (write 0.5 s pre-roll from ring buffer,       (write the hang tail, then
    │   then live audio; open a new segment)          `gap` of silence, close segment)
    └──────────────────────────────────────────────────────────────────────────┘
```

- **Gaps are removed.** While paused, nothing is written, so a day of a quiet repeater might become a few minutes of audio. A short silence (`gap`, default 250 ms) separates transmissions so they don't run together on playback.
- **Segment index.** The file is continuous but its timeline isn't, so every transmission is recorded as a **segment**: `{file_offset_s, start_utc, duration_s, band, freq_hz, mode}`. Segments are:
  - appended to a sidecar `*.segments.jsonl`, append-only and crash-safe;
  - mirrored into SQLite `recording_segments`.

  This maps any point in the file back to wall-clock time, and the UI uses it to list and seek transmissions.
- **Squelch source.** The FTDI CTS (MAIN) / DSR (SUB) lines (hardware doc §4). If those aren't wired, the software noise squelch (ADR-0002) is used instead.
- **Rotation:**
  - When the file passes `--rec-rotate-mb` (default **200 MB**), it is rotated **at the next pause**, so a transmission is never split.
  - A hard cap at 110 % of the limit forces a cut, even mid-transmission. The segment then continues in the next part, marked `continued: true`.
  - Optional `--rec-rotate-daily` also rotates at 00:00 UTC (default off).
  - Example: at mono 48 kHz FLAC (about 2–3 MB per minute of *actual traffic*), 200 MB holds about 70–100 hours of transmissions.
- **Naming:** `recordings/monitor/<band>/<startUTC>_<band>_<part>.flac`, for example `monitor/main/2026-10-02T141200Z_main_0001.flac`. Each part has its own `.segments.jsonl`.
- **Durability of a long-open file:**
  - At each segment end the writer flushes and fsyncs.
  - The FLAC header's total-sample count is only finalized on close. A crash leaves a `.partial` file, which startup recovery repairs from the data actually written (§1).
  - The segment index is append-only, so it survives the crash.
- **Satellite mode:** squelch is bypassed there (ADR-0002), which would make the monitor record continuously. So while the radio is in satellite mode, band monitors **auto-pause**. That stretch of time is covered by the pass recording instead.
- **Retune awareness:** a frequency or mode change during a segment closes that segment and opens a new one, so each segment has exactly one frequency.

### 3. Pass scheduler: `internal/tracker/scheduler`

- **What it does:** per-satellite **"record passes"** settings (SQLite `pass_schedule`: satellite, transponder, min elevation, enabled) drive unattended recording. The scheduler computes upcoming passes with the existing orbit code and starts a tracker session with `record: true` at AOS − `PreAOS`, so the radio is parked and Doppler-ready.
- **Conflicts:** it never preempts a session the operator started. If a pass overlaps an active operator session, it is skipped and shown as `skipped (busy)` in the UI.
- **Receive only:** the scheduler never transmits. Auto-recorded passes are RX-only. The arbiter (ADR-0002) is not involved, and the never-PTT-live rule is unaffected.

### 4. Metadata and storage

**Files:**

- Path: `$XDG_DATA_HOME/radio-ctl/recordings/YYYY/MM/DD/<startUTC>_<label>.flac`, plus a sidecar `.json`. Example: `2026-10-02T141200Z_ISS.flac`.
- Rotation: `--rec-rotate-mb` (default 200) for every recording type. Parts are named `_0001`, `_0002`, and so on, and linked by a shared `recording_id`.
- Retention: `--rec-max-gb` (default 20) and `--rec-max-days` (default 90). Whole parts are deleted, oldest first. Starred recordings are never auto-deleted.

**Sidecar** (also indexed in SQLite, new migration `recordings` + `recording_events`):

```json
{
  "id": "01J9…", "trigger": "pass", "label": "ISS",
  "start": "2026-10-02T14:12:00Z", "end": "2026-10-02T14:23:04Z",
  "channels": ["main_rx", "sub_rx", "tx"], "sample_rate": 48000, "format": "flac",
  "satellite": {"name": "ISS", "norad": 25544, "transponder": "FM voice",
                "aos": "…", "tca": "…", "los": "…", "max_el": 67.2},
  "track":  [{"t": 0.0, "az": 201.3, "el": 0.4, "dl_hz": 145803450, "ul_hz": 145196550}, …],
  "events": [{"t": 62.1, "kind": "ptt", "on": true}, {"t": 64.8, "kind": "ptt", "on": false},
             {"t": 241.7, "kind": "packet", "ch": 0, "text": "RS0ISS>APWW11,…"},
             {"t": 300.2, "kind": "squelch", "band": "main", "open": true},
             {"t": 512.0, "kind": "overrun", "ms": 40}],
  "incomplete": false, "starred": false
}
```

- `t` is seconds from the start of the file.
- `track` is sampled every 5 s from tracker `Status`.
- `events` are copied from the `Bus` while recording.

### 5. API

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/v1/recordings?trigger=&sat=&from=&to=` | List recordings (metadata only) |
| `POST` | `/api/v1/recordings` | Start a manual recording `{label?, max_duration?}` |
| `DELETE` | `/api/v1/recordings/active` | Stop the active manual recording |
| `GET` | `/api/v1/recordings/{id}` | Sidecar JSON |
| `GET` | `/api/v1/recordings/{id}/audio` | FLAC/WAV with **HTTP Range** support ([`http.ServeContent`](https://pkg.go.dev/net/http#ServeContent)) so the player can seek without downloading |
| `GET` | `/api/v1/recordings/{id}/audio?format=wav&ch=main_rx` | Transcoded or channel-extracted download |
| `GET` | `/api/v1/recordings/{id}/peaks` | Precomputed waveform peaks (about 1000 per minute per channel), written at close, so the browser never decodes a whole pass to draw it |
| `POST` | `/api/v1/recordings/{id}/redecode` | Run the main/sub channels through Direwolf offline (`direwolf -c <conf> -` reading stdin, see [User Guide](https://github.com/wb2osz/direwolf/blob/master/doc/User-Guide.pdf)); new packets are merged into `events` |
| `PATCH` | `/api/v1/recordings/{id}` | Star, label, notes |
| `DELETE` | `/api/v1/recordings/{id}` | Delete |
| `GET/PUT` | `/api/v1/pass-schedule` | Per-satellite auto-record settings |

| `PUT` | `/api/v1/monitors/{band}` | Enable or disable the band monitor `{enabled, hang?, gap?}` |
| `GET` | `/api/v1/monitors/{band}/segments?from=&to=&freq=` | List transmissions across all parts (file, offset, UTC, duration, frequency) |

WebSocket events: `rec.started`, `rec.stopped`, `rec.overrun`, `rec.rotated`, `monitor.segment` (live, one per transmission), `schedule.next`.

### 6. UI: `ui/src/components/recordings/`

```
┌ Recordings ──────────────────────────────────────────────────────────────┐
│ Filter: [All triggers ▾] [Satellite: any ▾] [Last 7 days ▾]  Disk 2.1/20 GB│
│                                                                          │
│ ● 2026-10-02 14:12Z  ISS (25544)   FM 145.800  11m 04s  max el 67°  ★    │
│   2026-10-02 09:48Z  SO-50 (27607) FM 436.795   8m 31s  max el 23°       │
│   MONITOR MAIN  146.940 rptr  ● rec  part 0003 (143/200 MB)  1 284 tx    │
├──────────────────────────────────────────────────────────────────────────┤
│ ISS · 14:12:00Z → 14:23:04Z                                              │
│ elev  ▁▂▃▅▇█▇▅▃▂▁                                    AOS   TCA   LOS     │
│ MAIN  ▁▂▅▇▇▆▅▇█▇▆▅▃▂▁  [M] [S] pan ◀──●──▶                               │
│ SUB   ▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁  [M] [S]                                           │
│ TX         ▇▇    ▇▇▇                                                     │
│ events  ┃PTT   ┃PTT  ◆pkt ◆pkt  ◆pkt          ▲squelch                   │
│        ──────────────●─────────────────────────────────                  │
│        ▶ 04:12 / 11:04   1.0×   [⬇ FLAC] [⬇ WAV] [↻ Re-decode]           │
│ Packets: 14:16:02 RS0ISS>APWW11 ... (click to jump)                      │
└──────────────────────────────────────────────────────────────────────────┘
```

- **Waveform:** [wavesurfer.js](https://github.com/katspaugh/wavesurfer.js) multi-track waveform built from `/peaks`, with streaming playback from `/audio`. Per-lane mute/solo/pan uses WebAudio (`ChannelSplitter` → per-channel gain/pan).
- **Timeline:** an elevation curve plus event markers. Clicking a packet or PTT marker seeks the player there.
- **Pass list:** the existing satellite pass list gets a ⏺ toggle per pass and per satellite ("record all passes ≥ 20°").
- **Header:** a global ⏺ indicator shows when anything is recording.
- **Monitor view (per band):**
  - A transmission log reads as one row per segment: UTC, duration, frequency and ▶.
  - "Play from here" plays continuously through segments and across rotated parts. The player shows wall-clock time from the segment index, not file time.
  - Filters: date range, frequency and minimum duration.
  - A live row appears as each `monitor.segment` arrives.

## Alternatives considered

| Option | Why not |
|---|---|
| Record in the browser (`MediaRecorder` on the WebRTC tracks) | Needs an open tab, so no unattended passes. It would capture Opus audio after the squelch gate (lossy and chopped), with no TX channel and no metadata. |
| Separate `arecord` process | Can't open the device radio-ctl owns, and has no TX channel or metadata. It would need ALSA `dsnoop` and duplicate the hub. |
| Opus/Ogg as the primary format | Lossy, so it can't be reliably re-decoded by Direwolf. It is kept as an optional derived download for compact voice archives. |
| Record to WAV only | Simplest, but about twice the disk of FLAC. Kept as the fallback writer. |

## Consequences

- Disk usage needs retention limits (defaults above). Disk usage is shown in the UI.
- One new migration and one new package, plus the scheduler. No new runtime dependencies beyond a pure-Go FLAC encoder.
- The scheduler means radio-ctl changes frequency unattended at AOS − 2 min. It only acts when the operator has opted in per satellite, and never over an operator session.
- Re-decode reuses Direwolf, so it requires the same binary as ADR-0001.

## Validation plan

1. **Unit (FakeRig + synthetic hub):**
   - Feed a 3-channel tone pattern and check bit-exact FLAC round-trip.
   - Check pre/post-roll boundaries.
   - Check `overrun` markers under a stalled writer.
   - Check `.partial` recovery after kill -9.
2. **Tracker/scheduler with a fake clock:**
   - The session starts at AOS − 2 min and the recording at AOS − 30 s.
   - The recording stops at LOS + 30 s.
   - An overlapping operator session is skipped.
3. **Re-decode:** record the [WA8LMF test CD](https://github.com/wb2osz/direwolf/blob/master/doc/WA8LMF-TNC-Test-CD-Results.pdf) audio through the hub, re-decode it, and check that the packet count matches the live decode.
4. **Band monitor (fake squelch source + fake clock):**
   - A pause writes nothing, and the 0.5 s pre-roll and 2 s hang are exact.
   - A `gap` of silence separates segments.
   - Rotation happens at the first pause after 200 MB and never mid-segment below the 110 % hard cap.
   - The segment index stays consistent across parts and after kill -9.
   - Satellite mode auto-pauses the monitor.
5. **API:** Range requests seek correctly (Chrome/Firefox `<audio>`), and `/peaks` matches the audio length.
6. **On air:** record one real ISS/FM satellite pass unattended and review the timeline (RX only).
