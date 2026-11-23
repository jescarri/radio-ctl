// Browser audio (ADR-0002): one WebRTC session to radio-ctl carrying the
// MAIN and SUB receivers as two tracks, the microphone up, and a "ptt" data
// channel. The browser mixes the bands with WebAudio (gain, mute, pan).
//
// PTT is momentary and cannot stick: while held, {"ptt":true,"seq":n} goes
// out every 100 ms; the server unkeys after 500 ms without one, on ICE loss,
// or on its time-out timer. Releasing, hiding the tab or losing focus sends
// {"ptt":false} at once (best effort; the server's timer is authoritative).
import { api as defaultApi, type Api } from './api';

export type LinkState = 'idle' | 'connecting' | 'connected' | 'error';
export type TxState = 'off' | 'keying' | 'on' | 'denied';

/** Maps dBFS to a 0..100 meter position (-60 dBFS = empty). */
export function meterPct(dbfs: number | undefined): number {
  if (dbfs === undefined || !Number.isFinite(dbfs)) return 0;
  return Math.max(0, Math.min(100, ((dbfs + 60) / 60) * 100));
}

export interface PttReply {
  type: 'tx';
  state: 'on' | 'off' | 'denied' | 'error';
  reason?: string;
  seq?: number;
}

/** The PTT heartbeat, separated from WebRTC so it can be unit-tested. */
export class PttDriver {
  #timer: ReturnType<typeof setInterval> | null = null;
  #seq = 0;
  constructor(
    private send: (msg: string) => void,
    public interval = 100,
  ) {}

  get held(): boolean {
    return this.#timer !== null;
  }

  down() {
    if (this.#timer) return;
    const beat = () => this.send(JSON.stringify({ ptt: true, seq: ++this.#seq }));
    beat();
    this.#timer = setInterval(beat, this.interval);
  }

  up() {
    const was = this.#timer !== null;
    if (this.#timer) clearInterval(this.#timer);
    this.#timer = null;
    if (was) this.send(JSON.stringify({ ptt: false, seq: ++this.#seq }));
  }
}

export interface BandMix {
  gain: number; // 0..1.5
  muted: boolean;
  pan: number; // -1..1
}

export class AudioLink {
  state = $state<LinkState>('idle');
  error = $state<string | null>(null);
  /** The session sends the microphone (needed to transmit). */
  mic = $state(false);
  tx = $state<TxState>('off');
  txReason = $state('');
  /** Satellite preset: hear the downlink (MAIN), mute SUB. */
  satPreset = $state(false);
  bands = $state<[BandMix, BandMix]>([
    { gain: 1, muted: false, pan: 0 },
    { gain: 1, muted: false, pan: 0 },
  ]);

  #pc: RTCPeerConnection | null = null;
  #dc: RTCDataChannel | null = null;
  #ctx: AudioContext | null = null;
  #nodes: { gain: GainNode; pan: StereoPannerNode; el: HTMLAudioElement }[] = [];
  #stream: MediaStream | null = null;
  #id: string | null = null;
  #ptt: PttDriver;
  #saved: [boolean, boolean] = [false, false];

  constructor(private api: Api = defaultApi) {
    this.#ptt = new PttDriver((m) => {
      if (this.#dc?.readyState === 'open') this.#dc.send(m);
    });
  }

  /** True when the page may use the microphone (HTTPS or localhost). */
  get micAllowed(): boolean {
    return !!globalThis.isSecureContext && !!globalThis.navigator?.mediaDevices?.getUserMedia;
  }

  async connect(withMic: boolean) {
    if (this.state === 'connecting' || this.state === 'connected') return;
    this.state = 'connecting';
    this.error = null;
    try {
      // Created inside the click: browsers only start audio from a gesture.
      this.#ctx = new AudioContext();
      const pc = new RTCPeerConnection({ iceServers: [] });
      this.#pc = pc;
      const main = pc.addTransceiver('audio', { direction: 'recvonly' });
      const sub = pc.addTransceiver('audio', { direction: 'recvonly' });
      this.mic = false;
      if (withMic && this.micAllowed) {
        this.#stream = await navigator.mediaDevices.getUserMedia({
          // The radio has its own ALC/limiter: no browser AGC.
          audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: false },
        });
        pc.addTransceiver(this.#stream.getAudioTracks()[0], { direction: 'sendonly' });
        this.mic = true;
      }
      pc.ontrack = (e) => {
        const idx = e.transceiver === sub ? 1 : e.transceiver === main ? 0 : -1;
        // One stream per band: both server tracks share a stream id, and
        // createMediaStreamSource on a two-track stream plays whichever track
        // id sorts first (random), so a band could get the other's audio.
        if (idx >= 0) this.#route(idx, new MediaStream([e.track]));
      };
      pc.onconnectionstatechange = () => {
        const s = pc.connectionState;
        if (s === 'connected') this.state = 'connected';
        if (s === 'failed' || s === 'closed') this.#fail(`connection ${s}`);
        if (s === 'disconnected') this.pttUp();
      };
      const dc = pc.createDataChannel('ptt', { ordered: true });
      this.#dc = dc;
      dc.onmessage = (m) => this.#onReply(JSON.parse(String(m.data)) as PttReply);
      dc.onclose = () => this.#ptt.up();

      await pc.setLocalDescription(await pc.createOffer());
      await gathered(pc);
      const ans = await this.api.audioOffer(pc.localDescription!.sdp);
      this.#id = ans.id;
      await pc.setRemoteDescription({ type: 'answer', sdp: ans.sdp });
      await this.#ctx.resume();
    } catch (e) {
      this.#fail((e as Error).message);
    }
  }

  async disconnect() {
    this.pttUp();
    const id = this.#id;
    this.#teardown();
    this.state = 'idle';
    if (id) await this.api.audioHangup(id).catch(() => {});
  }

  #fail(msg: string) {
    this.#teardown();
    this.state = 'error';
    this.error = msg;
  }

  #teardown() {
    this.#ptt.up();
    this.tx = 'off';
    this.#dc?.close();
    this.#pc?.close();
    this.#stream?.getTracks().forEach((t) => t.stop());
    for (const n of this.#nodes) {
      n.el.pause();
      n.el.srcObject = null;
    }
    this.#ctx?.close().catch(() => {});
    this.#pc = this.#dc = this.#ctx = this.#stream = this.#id = null;
    this.#nodes = [];
    this.mic = false;
  }

  #route(idx: number, stream: MediaStream) {
    const ctx = this.#ctx!;
    // Chrome only feeds a remote WebRTC stream into WebAudio while a media
    // element is playing it; the element stays muted.
    const el = new Audio();
    el.muted = true;
    el.srcObject = stream;
    el.play().catch(() => {});
    const gain = ctx.createGain();
    const pan = ctx.createStereoPanner();
    ctx.createMediaStreamSource(stream).connect(gain).connect(pan).connect(ctx.destination);
    this.#nodes[idx] = { gain, pan, el };
    this.#apply(idx);
  }

  #apply(idx: number) {
    const n = this.#nodes[idx];
    if (!n) return;
    const b = this.bands[idx];
    n.gain.gain.value = b.muted ? 0 : b.gain;
    n.pan.pan.value = b.pan;
  }

  setGain(idx: number, v: number) {
    this.bands[idx].gain = v;
    this.#apply(idx);
  }

  setPan(idx: number, v: number) {
    this.bands[idx].pan = v;
    this.#apply(idx);
  }

  toggleMute(idx: number) {
    this.bands[idx].muted = !this.bands[idx].muted;
    this.#apply(idx);
  }

  /** Satellite preset: downlink (MAIN) on, SUB muted; off restores. */
  setSatPreset(on: boolean) {
    if (on === this.satPreset) return;
    if (on) {
      this.#saved = [this.bands[0].muted, this.bands[1].muted];
      this.bands[0].muted = false;
      this.bands[1].muted = true;
    } else {
      [this.bands[0].muted, this.bands[1].muted] = this.#saved;
    }
    this.satPreset = on;
    this.#apply(0);
    this.#apply(1);
  }

  pttDown() {
    if (this.state !== 'connected') {
      this.tx = 'denied';
      this.txReason = 'audio is not connected';
      return;
    }
    if (!this.mic) {
      this.tx = 'denied';
      this.txReason = 'connect with the microphone to transmit';
      return;
    }
    if (this.#ptt.held) return;
    this.tx = 'keying';
    this.txReason = '';
    this.#ptt.down();
  }

  pttUp() {
    if (!this.#ptt.held) {
      if (this.tx === 'keying' || this.tx === 'on') this.tx = 'off';
      return;
    }
    this.#ptt.up();
    if (this.tx !== 'denied') this.tx = 'off';
  }

  #onReply(r: PttReply) {
    if (r.type !== 'tx') return;
    if (r.state === 'on' && this.#ptt.held) this.tx = 'on';
    if (r.state === 'denied' || r.state === 'error') {
      this.#ptt.up();
      this.tx = 'denied';
      this.txReason = r.reason ?? 'refused';
    }
  }
}

/** Resolves when ICE gathering completes (no trickle), or after 2 s. */
function gathered(pc: RTCPeerConnection): Promise<void> {
  if (pc.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise((resolve) => {
    const t = setTimeout(resolve, 2000);
    pc.addEventListener('icegatheringstatechange', () => {
      if (pc.iceGatheringState === 'complete') {
        clearTimeout(t);
        resolve();
      }
    });
  });
}

export const audioLink = new AudioLink();
