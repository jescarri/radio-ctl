// Live radio state for the UI: the /ws hello snapshot kept current by the
// event stream, with reconnect and a full refresh after every (re)connect.
import { api as defaultApi, type Api } from './api';
import type { AudioState, AudioStatus, BandDisplay, Info, RadioEvent, RadioState, TNCStatus, TrackingStatus, TXState } from './types';

export interface LogEntry {
  at: Date;
  text: string;
  source?: string;
}

type SocketFactory = (url: string) => WebSocket;

const emptyBand = (): BandDisplay => ({
  freq_hz: 0, mode: '', width_hz: 0, narrow: false, tone_on: false, tsql_on: false,
});

export class Radio {
  connected = $state(false);
  info = $state<Info | null>(null);
  state = $state<RadioState | null>(null);
  log = $state<LogEntry[]>([]);
  /** Incremented on every catalog change so consoles can reload. */
  catalogVersion = $state(0);
  lastError = $state<string | null>(null);
  /** The Doppler tracker, pushed every second while a session runs. */
  tracking = $state<TrackingStatus | null>(null);
  /** Incremented when the station or orbital elements change. */
  orbitVersion = $state(0);
  /** The audio hub (meters, squelch gates), pushed ~10 times a second. */
  audio = $state<AudioState | null>(null);
  /** The TX arbiter (switches, callsign, current lease). */
  tx = $state<TXState | null>(null);

  /** TNC state (Direwolf), from the hello and tnc.state events. */
  tnc = $state<TNCStatus | null>(null);

  #listeners = new Set<(e: RadioEvent) => void>();
  #ws: WebSocket | null = null;
  #retry: ReturnType<typeof setTimeout> | null = null;
  #closed = false;

  constructor(
    public api: Api = defaultApi,
    private socket: SocketFactory = (u) => new WebSocket(u),
  ) {}

  /** The receiver the radio has selected; 'Main' while unknown (read-only). */
  get band(): 'Main' | 'Sub' {
    return this.state?.band === 'Sub' ? 'Sub' : 'Main';
  }

  /** Display of a receiver. While the selected band is unknown (read-only
   * mode) the radio's current VFO is shown in the MAIN slot. */
  display(key: 'Main' | 'Sub'): BandDisplay {
    const b = this.state?.bands ?? {};
    if (key === 'Main' && !b.Main && b.currVFO) return b.currVFO;
    return b[key] ?? emptyBand();
  }

  get readOnly(): boolean {
    return !!this.info?.read_only;
  }

  connect(url = defaultWSURL()) {
    this.#closed = false;
    const ws = this.socket(url);
    this.#ws = ws;
    ws.onopen = () => {
      this.connected = true;
    };
    ws.onclose = () => {
      this.connected = false;
      if (!this.#closed) this.#retry = setTimeout(() => this.connect(url), 2000);
    };
    ws.onmessage = (m) => this.receive(JSON.parse(String(m.data)));
  }

  close() {
    this.#closed = true;
    if (this.#retry) clearTimeout(this.#retry);
    this.#ws?.close();
  }

  receive(msg: { type: string; data?: unknown }) {
    if (msg.type === 'hello') {
      const d = msg.data as { info: Info; state: RadioState; tracking?: TrackingStatus; audio?: AudioState; tx?: TXState; tnc?: TNCStatus };
      this.tnc = d.tnc ?? null;
      this.info = d.info;
      this.state = d.state;
      this.tracking = d.tracking ?? null;
      this.audio = d.audio ?? null;
      this.tx = d.tx ?? null;
      this.refresh('all');
    } else if (msg.type === 'audio') {
      this.audio = { ...(this.audio ?? { enabled: true }), enabled: true, status: msg.data as AudioStatus };
    } else if (msg.type === 'tx') {
      this.tx = msg.data as TXState;
    } else if (msg.type === 'tracking') {
      this.#tracked(msg.data as TrackingStatus);
    } else if (msg.type === 'event') {
      const e = msg.data as RadioEvent;
      this.apply(e);
      for (const l of this.#listeners) l(e);
    }
  }

  /** Re-reads the radio (both receivers when possible). */
  async refresh(scope: 'true' | 'all' = 'true') {
    try {
      this.state = await this.api.state(scope);
    } catch (e) {
      this.note(`refresh failed: ${(e as Error).message}`);
    }
  }

  #band(key: string | undefined): BandDisplay | null {
    if (!this.state || !key) return null;
    return (this.state.bands[key] ??= emptyBand());
  }

  /** Registers a listener for every bus event (the TNC views use it). */
  subscribe(fn: (e: RadioEvent) => void): () => void {
    this.#listeners.add(fn);
    return () => this.#listeners.delete(fn);
  }

  apply(e: RadioEvent) {
    if (e.kind === 'tnc.state') {
      if (e.data) this.tnc = e.data as TNCStatus;
      if (e.text) this.note(`TNC: ${e.text}`, 'error');
      return;
    }
    const s = this.state;
    if (!s) return;
    const b = this.#band(e.vfo);
    switch (e.kind) {
      case 'freq':
        if (b && e.hz) b.freq_hz = e.hz;
        this.note(`${e.vfo} ${(e.hz! / 1e6).toFixed(5)} MHz`, e.source);
        break;
      case 'mode':
        if (b) {
          b.mode = e.mode ?? '';
          b.width_hz = e.width ?? 0;
          b.narrow = (e.width ?? 0) > 0 && (e.width ?? 0) < normalWidth(b.mode);
        }
        this.note(`${e.vfo} ${e.mode}`, e.source);
        break;
      case 'vfo':
        if (e.vfo === 'Main' || e.vfo === 'Sub') s.band = e.vfo;
        if (e.text === 'XCHG') this.refresh('all');
        break;
      case 'repeater':
        if (b && e.name === 'shift') b.shift = e.text;
        if (b && e.name === 'offset' && e.value !== undefined) b.offset_hz = e.value;
        break;
      case 'tone':
        if (b && e.value !== undefined) {
          if (e.name === 'ctcss') b.tone_hz = e.value;
          else b.tsql_hz = e.value;
        }
        break;
      case 'func':
        if (e.name) s.funcs[e.name] = !!e.on;
        if (b && e.name === 'TONE') b.tone_on = !!e.on;
        if (b && e.name === 'TSQL') b.tsql_on = !!e.on;
        break;
      case 'satellite':
        s.sat_mode = !!e.on;
        s.funcs.SATMODE = !!e.on;
        this.note(`satellite mode ${e.on ? 'on' : 'off'}`);
        break;
      case 'level':
        if (e.name && e.value !== undefined) s.levels[e.name] = e.value;
        break;
      case 'meter':
        if (e.name === 'STRENGTH' && e.value !== undefined) s.smeter_db = e.value;
        if (e.name === 'RAWSTR' && e.value !== undefined) s.smeter_raw = e.value;
        break;
      case 'squelch':
        s.squelch_open = !!e.on;
        break;
      case 'split':
        s.split = !!e.on;
        break;
      case 'memory':
        if (e.name === 'select' && e.value !== undefined) s.mem_channel = e.value;
        break;
      case 'preset':
        this.note(`applied ${e.name}`);
        this.refresh();
        break;
      case 'catalog':
        // station / tles only move orbits; satellite changes move both the
        // lists and the set of satellites whose passes are shown.
        if (e.name !== 'station' && e.name !== 'tles') this.catalogVersion++;
        if (e.name !== 'repeater' && e.name !== 'simplex' && e.name !== 'settings') this.orbitVersion++;
        break;
      case 'ptt':
        s.ptt = !!e.on;
        break;
      case 'tx':
        // TX arbiter grant / deny / release: log it and re-read the lease.
        if (e.text) this.note(`TX ${e.name ? e.name + ' ' : ''}${e.text}`, e.text.startsWith('denied') || e.text.startsWith('PTT OFF') ? 'error' : undefined);
        Promise.resolve()
          .then(() => this.api.tx())
          .then((t) => (this.tx = t))
          .catch(() => {});
        break;
    }
  }

  #tracked(t: TrackingStatus) {
    const prev = this.tracking;
    this.tracking = t;
    if (prev && prev.state !== t.state) {
      const what = t.satellite ? `${t.satellite} ${t.transponder ?? ''}`.trim() : 'tracking';
      this.note(`${what}: ${t.state}${t.reason ? ` — ${t.reason}` : ''}`, t.state === 'paused' ? 'error' : undefined);
    }
  }

  note(text: string, source?: string) {
    this.log = [{ at: new Date(), text, source }, ...this.log].slice(0, 200);
  }

  /** Runs an API call, recording failures for the status line. */
  async run<T>(what: string, fn: () => Promise<T>): Promise<T | undefined> {
    try {
      const r = await fn();
      this.lastError = null;
      return r;
    } catch (e) {
      this.lastError = `${what}: ${(e as Error).message}`;
      this.note(this.lastError, 'error');
      return undefined;
    }
  }
}

export function normalWidth(mode: string): number {
  return mode === 'FM' ? 15000 : mode === '' ? 0 : 2300;
}

export function defaultWSURL(): string {
  const l = globalThis.location;
  if (!l) return 'ws://localhost:8080/ws';
  return `${l.protocol === 'https:' ? 'wss' : 'ws'}://${l.host}/ws`;
}

export const radio = new Radio();
