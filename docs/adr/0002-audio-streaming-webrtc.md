# ADR-0002: Browser audio streaming with WebRTC (Pion), with radio-ctl as the audio hub

- Status: **Accepted — implemented 2026-10-02** (PCMU codec; Opus deferred, see below)
- Date: 2026-10-01 (rev 2, 2026-10-02: scope reduced to 1200 bps; 9600 deferred)
- Related: [ADR-0001 Direwolf integration](0001-direwolf-integration.md),
  [IC-910H audio interface](../hardware/ic910-audio-interface.md)

## Implementation status (2026-10-02)

| Part | Where | Notes |
|---|---|---|
| Audio hub, fan-out taps, meters | `internal/audio` | `yobert/alsa` backend verified capturing the UCA202 (`hw:CARD=CODEC`). `exec` fallback via `arecord`/`aplay`. `FakeSource` for `--fake-rig` |
| Squelch gates | `internal/audio` (software), `internal/transport/modem.go` (FTDI) | `--squelch software` (default) until the NPN buffers are wired; `--squelch hardware` (alias `ftdi`) reads the FTDI lines, with `--squelch-invert[-main|-sub]` for polarity and `--ftdi-latency 1` for a snappier gate. Satellite mode (CI-V or tracker) and "gate off" bypass the gate. The software squelch leaves SSB/CW ungated |
| TX arbiter | `internal/txarb` | Lease, dead-man 500 ms, TOT 180/30 s, drain-before-unkey, PTT read-back, interlock on all other PTT paths |
| WebRTC | `internal/rtc` | Pion v4. **PCMU** (the §2 fallback) in both directions. One ICE UDP port (`--webrtc-udp`), WHEP-style `POST /api/v1/audio/session` |
| Browser | `ui/src/lib/audio.svelte.ts`, `ui/src/components/audio/AudioBar.svelte` | Two tracks mixed in WebAudio (gain/mute/pan), SAT preset, hold-to-talk (button or Space), heartbeat 100 ms |
| CSRF / TLS | `internal/api/audio.go`, `--tls-cert/--tls-key` | Same-origin check on writes and WS upgrades whenever `--allow-transmit`. Auth is left to the reverse proxy |

Validated with FakeRig only: `internal/txarb`, `internal/rtc` (a Pion client stands in for
the browser: dead-man ≤ 600 ms, unkey on hang-up and peer loss) and Playwright
(`ui/e2e/audio.spec.ts`, headless Chromium receiving RTP). On-air steps (§ Validation 4)
are for the operator.

Deferred: Opus (swap the codec behind `rtc`; ~24 kbit/s instead of 64), the 10-minute
latency/dropout soak, and `tc netem` network-drop tests.

## Context

Voice goal: hear the radio in the browser and talk from the laptop mic. This covers FM
repeaters, FM satellites and SSB/CW linear transponders, which are full-duplex (uplink on SUB,
downlink on MAIN). The same physical audio also feeds Direwolf (ADR-0001).

Requirements:

| # | Requirement | Why |
|---|---|---|
| R1 | Mouth-to-RF and RF-to-ear latency **< 300 ms** on the LAN | Repeater turn-taking, and hearing your own satellite downlink while you talk |
| R2 | MAIN and SUB as **separate** streams, each mutable and pannable | Satellite full-duplex: listen to the downlink only. APRS band muted while on a repeater. |
| R3 | Browser PTT that **cannot get stuck** | Wi-Fi drop, closed tab or a sleeping laptop must unkey the radio |
| R4 | Voice and TNC never transmit at the same time | One transmitter, one DATA IN pin |
| R5 | Direwolf gets **lossless** PCM, never codec audio | AFSK decode margins (and FX.25 FEC) degrade with a lossy codec; also keeps 9600 possible later |
| R6 | Works headless on a small Linux box, and keeps radio-ctl **cgo-free** | Current project constraint (`modernc.org/sqlite`) |
| R7 | Remote use (outside the LAN) is possible later without redesign | |

## Decision

### 1. radio-ctl owns the sound card — `internal/audio`
- radio-ctl opens the UCA202/222 directly (`hw:CARD=CODEC`, 48 kHz, S16LE, stereo, 10 ms periods) with the pure-Go ALSA binding [yobert/alsa](https://github.com/yobert/alsa) (no cgo, satisfies R6). Fallback if that binding proves unreliable: `arecord`/`aplay` subprocesses piping raw PCM, which is also cgo-free.
- On desktops running PipeWire, the card is excluded from WirePlumber with a device rule ([WirePlumber ALSA config](https://pipewire.pages.freedesktop.org/wireplumber/daemon/configuration/alsa.html)), so radio-ctl gets exclusive, glitch-free access.
- The **hub fan-out** for RX sends each 10 ms stereo block to three places:
  1. Direwolf, as lossless UDP PCM (R5, ADR-0001).
  2. The WebRTC encoder, one mono track per band. Outside satellite mode, each track is gated by a **software squelch**. **In satellite mode the gate is bypassed and both tracks are always open.** Satellite mode is detected from CI-V `1A 07` or an active tracker session. Weak transponder and downlink signals must never be chopped. A per-band manual override in the UI also turns the gate off. DATA AF OUT is never squelched by the radio (manual p. 52), so radio-ctl uses the radio's **hardware per-band squelch**. DATA pin 6 (SQL) goes through an NPN buffer to the CI-V cable's FT232R modem-status inputs (MAIN → CTS#, SUB → DSR#). They are read with `TIOCMIWAIT`/`TIOCMGET` on the already-open port, with no CI-V traffic (hardware doc §4). CI-V `15 01` is not used: it reports only the selected band (manual p. 79). Fallback: a software noise squelch on the audio. Direwolf (1) always gets ungated audio.

  **Implementation.** `transport.Serial` gains a `ModemStatus()` reader over the fd it already holds: a goroutine blocks in the `TIOCMIWAIT` ioctl and reads `TIOCMGET` on each edge (10 ms `TIOCMGET` poll as fallback), then publishes `rig.Event{Kind: EventDCD, VFO: "MAIN"|"SUB", On: …}` on the existing `rig.Bus`, which this gate subscribes to. **Polarity is doubly inverted and that is correct:** the radio's SQL is 0 V = open / +8 V = closed, and the common-emitter buffer inverts again, so a present signal drives the FTDI input HIGH = `TIOCM_CTS`/`TIOCM_DSR` *clear*. Hence `squelchOpen := bits & TIOCM_CTS == 0` (MAIN) / `bits & TIOCM_DSR == 0` (SUB), with a per-band `invert` flag whose default is set on the bench. The buffer's inversion was validated on a protoboard (10 kHz function-generator sweep, hardware doc §4 *Bench validation*); the end-to-end `TIOCM` sense is confirmed against the live rig. Full implementation spec and wiring: hardware doc §4.
  3. A level meter on the existing WebSocket.
- The **TX mixer is an arbiter, not a mixer.** It forwards exactly one source to Line-Out L: Direwolf (loopback) **or** browser voice (R4).

### 2. Transport — WebRTC with [Pion](https://github.com/pion/webrtc) (pure Go)
- **Signaling** uses the existing HTTP API with a single POST exchange, in the style of WHIP/WHEP ([RFC 9725](https://www.rfc-editor.org/rfc/rfc9725)): `POST /api/v1/audio/session` (SDP offer) → SDP answer, and `DELETE` to hang up. There is no extra signaling server.
- **Media:**
  - **Down:** two audio tracks, `main` and `sub` (R2). The browser mixes them with WebAudio gain and pan nodes. Satellite preset: downlink on, SUB muted.
  - **Up:** one track from `getUserMedia({audio:{echoCancellation:true, noiseSuppression:true, autoGainControl:false}})`. AGC is off because the radio has its own ALC and limiter.
- **Codec:** Opus, 48 kHz mono, 20 ms frames, in-band FEC on, about 24 kbit/s per track. Encoding in Go uses a **pure-Go Opus port**: [skrashevich/go-opus](https://github.com/skrashevich/go-opus) is transpiled from libopus with `modernc.org/ccgo`, the same approach as our `modernc.org/sqlite`. A candidate alternative is [thesyncim/gopus](https://github.com/thesyncim/gopus). **Fallback: G.711 PCMU.** It's mandatory-to-implement in WebRTC ([RFC 7874](https://www.rfc-editor.org/rfc/rfc7874)), trivial in pure Go, and its 8 kHz/64 kbit/s is plenty for 300–3000 Hz radio audio on a LAN. The codec sits behind an interface, so we can ship PCMU first if the Opus ports turn out immature.
- **Data channel `ptt`:** this is the PTT control path (R3), described in §3.
- **Network:**
  - LAN uses host ICE candidates only, with no STUN or TURN.
  - Remote use goes over Tailscale/WireGuard, which makes it LAN-equivalent with no TURN server. A public TURN deployment is possible later without changing the design (R7).
- **HTTPS is required for the page; a reverse proxy is the preferred way to get it.** Browsers expose `getUserMedia` only in secure contexts ([MDN](https://developer.mozilla.org/en-US/docs/Web/API/MediaDevices/getUserMedia)); `localhost` is the only exception. radio-ctl itself keeps serving plain HTTP on `127.0.0.1:8080`, and **Caddy** (or any reverse proxy) terminates TLS for the UI, REST, the WebSocket and the SDP signaling POST:
  - Caddy's [`reverse_proxy`](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy) passes WebSocket upgrades, `Range` requests and the `Host` header through unchanged.
  - Certificates: `tls internal` (Caddy's local CA, see [`tls`](https://caddyserver.com/docs/caddyfile/directives/tls)) or automatic `*.ts.net` certificates ([Tailscale + Caddy](https://tailscale.com/kb/1190/caddy-certificates)).
  - **WebRTC media does not go through the proxy.** After signaling, the browser and Pion exchange DTLS-SRTP directly over **UDP**. DTLS uses its own self-signed certificate, pinned by fingerprint in the SDP, so it needs no web PKI. radio-ctl therefore pins ICE to one UDP port with [`SettingEngine.SetICEUDPMux`](https://pkg.go.dev/github.com/pion/webrtc/v4#SettingEngine.SetICEUDPMux) (flag `--webrtc-udp`, default `:8443`), and the firewall must allow that UDP port from the LAN/tailnet.
  - If radio-ctl runs in a container or behind NAT, advertise the reachable address with [`SetNAT1To1IPs`](https://pkg.go.dev/github.com/pion/webrtc/v4#SettingEngine.SetNAT1To1IPs) (`--webrtc-public-ip`), or use host networking.
  - Optional `--tls-cert/--tls-key` let radio-ctl terminate TLS itself, for setups without a proxy.
  - **Auth before TX:** the WebSocket `CheckOrigin` currently accepts any origin (`internal/api/ws.go`). Once PTT and the mic are reachable, the REST/WS/signaling endpoints must require auth (Caddy `basic_auth`/`forward_auth`, or a radio-ctl session token) and a same-origin check. Otherwise any web page the operator visits could key the transmitter (CSRF).
  - RX-only listening also works over plain HTTP on the LAN.

### 3. TX arbiter and PTT safety — `internal/txarb` (shared with ADR-0001)
- **Lease model:** at most one active TX lease, with owner `voice:<session>` or `tnc`. The lease is granted only if `--allow-transmit` is set, a callsign is configured, and the operator has enabled TX in the UI.
- **Voice PTT is momentary.** While the button or space bar is held, the browser sends `{"ptt":true,"seq":n}` every **100 ms** on the data channel.
- **Dead-man release.** The server unkeys after **500 ms** without a heartbeat. It also unkeys when the ICE connection state changes away from `connected`, or when the tab's `visibilitychange` event fires. The browser side is best-effort; the server timer is authoritative.
- **TOT:** voice 180 s and data 30 s, both configurable. A hard CI-V `1C 00 00` is sent on expiry, followed by `T 0` reconciliation via `GetPTT`.
- **Ordering:**
  - Key: grant the lease, then CI-V PTT on, wait for the ACK, then open the audio gate.
  - Unkey: close the audio gate, drain the playback buffer (≤ 40 ms), then send CI-V PTT off.
- **9600 setting:** in scope, the radio's front-panel "9600" data mode stays OFF (hardware doc §8). If 9600 is added later, the arbiter must refuse voice TX while it is on, because DATA IN then feeds the 9600 limiter (manual p. 54).
- Every grant, deny and release becomes a `Bus` event and an audit-log line.
- Testing uses `FakeRig` only. The never-PTT-live rule ([DESIGN.md, Testing rules](../DESIGN.md#testing-rules)) for automated sessions is unchanged.

### 4. Satellite voice (SSB/FM transponders)
- The tracker already drives Doppler on both VFOs. Audio is the same two-track session: downlink = `main` track, and the uplink comes from the browser mic → DATA IN (MAIN pin 1) → transmitted on SUB in satellite mode.
- Hearing your own downlink is the full-duplex check. The radio's "SUB band mute" transmit set-mode item (manual, "Full duplex operation") must be **off** for this.

## Latency budget (LAN, target < 300 ms one way)

| Stage | ms |
|---|---|
| ALSA capture period + buffer | 10–20 |
| Opus 20 ms frame + encode | 25 |
| Network (LAN) | 1–5 |
| Browser jitter buffer (adaptive) | 40–80 |
| Browser output | 10–30 |
| **RX total** | **≈ 90–160** |
| TX: mic → browser → Pion → decode → ALSA playback | ≈ 90–160 |
| CAT PTT key-up (19200 baud CI-V, ACK) | ≈ 15–30, once per over |

## Alternatives considered

| Option | Why not |
|---|---|
| **WebSocket + raw PCM + AudioWorklet** | Simplest, but it runs over TCP: head-of-line blocking turns Wi-Fi loss into growing delay. No jitter buffer, echo cancellation or FEC, and about 768 kbit/s for stereo raw. Kept only as a debug "raw tap". |
| **External SFU (Janus, mediasoup, LiveKit)** | Another service to deploy and secure, for a 1-transmitter, few-listener use case. Pion embeds in the existing binary. |
| **PipeWire as the hub, with Direwolf and radio-ctl as PipeWire clients** | Good on a desktop, but adds a session daemon on a headless box. The TX arbiter would also become "mute nodes in a graph" instead of a single code path we can unit-test. Revisit if we add many external apps (fldigi, WSJT-X). |
| **Mumble / SvxLink / OpenWebRX** | Mumble and SvxLink need their own clients and servers. OpenWebRX is an SDR receive-only web UI. None of them integrates with our PTT authority. |
| **[pion/mediadevices](https://github.com/pion/mediadevices)** for capture and encode | Its Opus encoder and ALSA access use cgo, which breaks R6. |

## Consequences

- radio-ctl takes on real-time audio: two goroutines with lock-free ring buffers, and xrun counters exported as metrics. Audio must keep running even when the CI-V operation lock is busy.
- New dependencies, all pure Go: `pion/webrtc/v4`, an Opus port (or PCMU at first), and `yobert/alsa`.
- TLS configuration becomes part of the deployment story.
- Browser voice and Direwolf share one TX path, and that is enforced in code (R4), not by convention.

## Validation plan

1. **Loopback test:** a FakeRig plus a virtual ALSA card (`snd-aloop` on both sides). A test injects a 1 kHz tone, a headless Chrome WebRTC client records it, and the test asserts level, latency and that there are no dropouts over 10 minutes.
2. **Dead-man tests:** kill the browser, drop the network (`tc netem loss 100%`) and suspend the tab. Assert PTT goes off at ≤ 600 ms against FakeRig.
3. **Arbiter tests:** a voice lease blocks Direwolf `T 1` (`RPRT -11`) and the reverse. TOT expiry is checked. Drain-before-unkey ordering is checked through the FakeRig frame log.
4. **On air (operator, dummy load first):** check modulation on a second receiver, then a local repeater, then an FM satellite pass with downlink monitoring.
