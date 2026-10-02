# ADR-0004: Listener-side receive DSP (filters, notch, noise reduction) in the browser

- Status: **Proposed — deferred** (implement after ADR-0002 voice streaming and ADR-0003 recording ship)
- Date: 2026-10-02
- Related: [ADR-0001 Direwolf integration](0001-direwolf-integration.md),
  [ADR-0002 Audio streaming](0002-audio-streaming-webrtc.md),
  [ADR-0003 Recording](0003-recording.md),
  [IC-910H audio interface](../hardware/ic910-audio-interface.md)

## Context

Received audio from DATA AF OUT is raw. It is taken at the detector at a fixed level, without squelch (manual p. 52 and p. 13, where ACC AF is described as *"from the AF detector circuit"*). In practice this means:

- FM repeaters carry the CTCSS tone (67–254 Hz), plus hum.
- SSB/CW satellite downlinks carry broadband hiss, heterodynes and carriers.
- Levels vary a lot between stations and across a pass.

None of the planned components cleans this up for the listener:

| Component | Noise reduction / DSP |
|---|---|
| [Pion](https://github.com/pion/webrtc) | None. Transport only (ICE, DTLS-SRTP, RTP/RTCP, [interceptors](https://github.com/pion/interceptor) for NACK and congestion control). |
| Opus ([RFC 6716](https://www.rfc-editor.org/rfc/rfc6716), [opus-codec.org](https://opus-codec.org/)) | No noise reduction. It offers in-band FEC, packet-loss concealment and DTX. libopus 1.5's neural features are unlikely to be available in the pure-Go ports. |
| Browser capture (`getUserMedia`) | [noiseSuppression](https://developer.mozilla.org/en-US/docs/Web/API/MediaTrackConstraints/noiseSuppression), echo cancellation and AGC, applied **only to the local mic (TX)**. Remote tracks get nothing. |
| IC-910H DSP (`14 06` NR level, `16 40` NR, `16 41` ANF all answer on this unit) | Probably not present on DATA AF OUT, which is taken at the detector. This needs a bench check (§Validation 1). It also isn't per-listener, and it would alter Direwolf's input if it were. |

**Hard constraint:** Direwolf (ADR-0001) and the recorder (ADR-0003) must receive **unprocessed** audio. Noise reduction and narrow filters distort AFSK tone ratios and timing and reduce decode margin. Recordings must stay re-decodable.

## Decision

**All receive DSP runs in the browser, per listener, on the playback path only.** The server keeps sending unprocessed audio. Processing is applied after the WebRTC track is received (live) or after the file is fetched (recording playback). It never runs in radio-ctl's audio hub.

### Processing chain (per band track: MAIN and SUB independent)

```
 remote track / recording
   │
   ▼
 HPF ── LPF ── [Notch] ── [Auto-notch] ── [RNNoise] ── Compressor/AGC ── Gain ── Pan ── Mute/Solo ──▶ output
 300 Hz  2.8–3 kHz  manual     LMS, auto      neural NR     levels          per band
 (CTCSS, (hiss)     (carrier)  tracks tones   (speech)
  hum)
```

| Stage | Implementation | Default | Purpose |
|---|---|---|---|
| High-pass | [`BiquadFilterNode`](https://developer.mozilla.org/en-US/docs/Web/API/BiquadFilterNode) `highpass`, 300 Hz, Q 0.7 (two cascaded for 24 dB/oct) | **on** (FM) | Remove the CTCSS tone and hum |
| Low-pass | `BiquadFilterNode` `lowpass`, 2.8 kHz (SSB) / 3.0 kHz (FM) | **on** | Cut out-of-band hiss |
| Manual notch | `BiquadFilterNode` `notch`, frequency and Q from the UI | off | Kill one known carrier or heterodyne |
| Auto-notch (ANF) | [AudioWorklet](https://developer.mozilla.org/en-US/docs/Web/API/AudioWorklet), LMS adaptive line enhancer (about 100 lines of JS) | off | Track and remove drifting tones on SSB satellite passes, where Doppler moves them |
| Noise reduction | [RNNoise](https://github.com/xiph/rnnoise) compiled to WASM in an AudioWorklet, via [jitsi/rnnoise-wasm](https://github.com/jitsi/rnnoise-wasm) or [web-noise-suppressor](https://github.com/sapphi-red/web-noise-suppressor) | off | Suppress hiss on weak SSB/FM voice. Adds about 10 ms (480-sample frames at 48 kHz). Has a wet/dry mix control. |
| Compressor / AGC | [`DynamicsCompressorNode`](https://developer.mozilla.org/en-US/docs/Web/API/DynamicsCompressorNode), threshold −30 dB, ratio 6, attack 5 ms, release 250 ms | **on** | Even out levels across stations and through a pass |
| Gain / pan / mute / solo | `GainNode`, `StereoPannerNode` | — | Already part of ADR-0002 |

- **Presets:** `FM voice` (HPF + LPF 3 kHz + AGC), `SSB sat` (LPF 2.8 kHz + ANF + RNNoise + AGC), `CW` (bandpass at the CW pitch, about 500 Hz wide, + AGC), `Raw` (bypass everything).
- **Default by context:** in satellite mode (`1A 07` or a tracker session) the `SSB sat` preset or the FM-sat equivalent is selected automatically. Otherwise `FM voice`.
- **Bypass:** one-click A/B "Raw" toggle per band, to compare processed and raw audio.
- **Persistence:** settings are saved per user and band in `localStorage` (a per-viewer convenience). Shared defaults come from radio-ctl settings (`/api/v1/settings`).
- **Recording playback** (ADR-0003) uses the **same chain module** on the decoded file, so recordings can be listened to processed or raw.
- **Latency:** about 10–15 ms total with RNNoise, and under 1 ms without it. This is still within ADR-0002's 300 ms budget.

### Code layout

- `ui/src/lib/dsp/chain.ts`: builds and rebuilds the node graph from a settings object. Shared by live audio and recording playback.
- `ui/src/lib/dsp/worklets/anf.worklet.ts` and `rnnoise.worklet.ts`: worklets. The RNNoise WASM is lazy-loaded only when NR is enabled.
- `ui/src/components/audio/DspPanel.svelte`: per-band controls (preset, toggles, notch frequency/Q, NR mix, live spectrum from an `AnalyserNode`).

### TX side (out of scope here, noted for completeness)

ADR-0002 already sets `noiseSuppression: true, echoCancellation: true, autoGainControl: false` on the laptop mic. No further TX DSP is planned. TX speech processing (compressor, ALC) stays in the radio's mic chain.

## Alternatives considered

| Option | Why not (now) |
|---|---|
| Server-side DSP in radio-ctl's hub | It would sit on the shared path to Direwolf and the recorder, unless duplicated per listener. It costs server CPU and is the same for every listener. Possible later as a pure-Go option: RNNoise WASM in [wazero](https://github.com/tetratelabs/wazero), which keeps the build cgo-free. Useful only for something like a processed archive copy. |
| RNNoise via cgo in Go | Breaks the cgo-free build rule (ADR-0002 R6). |
| Use the radio's DSP (UT-106 NR/ANF over CI-V) | Probably not on DATA AF OUT, and it would affect Direwolf's input if it were. It is the same for everyone. It remains available for the speaker and headphones via the existing CI-V controls. |
| Browser `noiseSuppression` on remote audio | Not supported. The constraint applies only to capture tracks. |
| Heavier neural models (e.g. DeepFilterNet in WASM) | Better quality, but much larger downloads and CPU. Revisit if RNNoise proves insufficient on SSB. |

## Consequences

- Direwolf decoding and recordings are untouched by design.
- Every listener chooses their own processing. A weak laptop can disable RNNoise.
- About 100–200 KB of WASM is fetched on demand when NR is enabled.
- One shared DSP module serves both live audio and recording playback.

## Validation plan

1. **Bench (operator):**
   - Toggle the radio's NR (`16 40`) on and off while recording DATA AF OUT.
   - Confirm DATA AF OUT is unaffected (pre-DSP).
   - Document the result in the hardware doc.
2. **Unit (vitest + OfflineAudioContext):**
   - HPF attenuates 100 Hz by at least 20 dB.
   - LPF attenuates 4 kHz by at least 20 dB.
   - The notch removes a fixed 1 kHz tone by at least 30 dB.
   - ANF converges on a tone swept ±200 Hz within 0.5 s.
   - The Raw preset is bit-identical to the input.
3. **Integration:**
   - Assert that the server-side PCM sent to Direwolf and to the recorder is byte-identical whether DSP is on or off in any connected browser.
4. **Listening tests:**
   - A recorded FM repeater with CTCSS.
   - An SSB satellite pass with heterodynes.
   - Compare the presets against Raw, and tune the defaults.
