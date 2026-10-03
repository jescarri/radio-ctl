// TNC / APRS data for the TNC tab (ADR-0001): loaded over REST, kept live
// from the bus events (tnc.frame, aprs.station, aprs.message, tnc.session).
import type { Radio } from './radio.svelte';
import type { APRSMessage, APRSStation, RadioEvent, SessionLine, TNCFrame, TNCSession } from './types';

const MAX_FRAMES = 1000;

export class TNCData {
  frames = $state<TNCFrame[]>([]);
  stations = $state<Record<string, APRSStation>>({});
  messages = $state<APRSMessage[]>([]);
  sessions = $state<Record<string, TNCSession>>({});
  callsign = $state('');
  #unsub: (() => void) | null = null;

  constructor(private radio: Radio) {}

  async start() {
    this.#unsub = this.radio.subscribe((e) => this.event(e));
    await this.reload();
  }

  stop() {
    this.#unsub?.();
    this.#unsub = null;
  }

  async reload() {
    const api = this.radio.api;
    const [f, st, m, s] = await Promise.all([
      api.tncFrames(0, MAX_FRAMES).catch(() => ({ frames: [] as TNCFrame[] })),
      api.aprsStations('24h').catch(() => ({ stations: [] as APRSStation[] })),
      api.aprsMessages().catch(() => ({ messages: [] as APRSMessage[], callsign: '' })),
      api.tncSessions().catch(() => ({ sessions: [] as TNCSession[] })),
    ]);
    this.frames = f.frames;
    this.stations = Object.fromEntries(st.stations.map((x) => [x.call, x]));
    this.messages = m.messages;
    this.callsign = m.callsign;
    this.sessions = Object.fromEntries(s.sessions.map((x) => [x.remote, x]));
  }

  event(e: RadioEvent) {
    switch (e.kind) {
      case 'tnc.frame': {
        const f = e.data as TNCFrame;
        this.frames = [...this.frames, f].slice(-MAX_FRAMES);
        break;
      }
      case 'aprs.station': {
        const s = e.data as APRSStation;
        this.stations[s.call] = s;
        break;
      }
      case 'aprs.message': {
        const m = e.data as APRSMessage;
        const i = this.messages.findIndex((x) => x.id === m.id);
        if (i >= 0) this.messages[i] = m;
        else this.messages = [...this.messages, m];
        break;
      }
      case 'tnc.session': {
        const d = e.data as { remote: string; state: TNCSession['state']; lines?: SessionLine[] };
        const cur = this.sessions[d.remote] ?? { remote: d.remote, state: d.state, incoming: false, since: new Date().toISOString(), lines: [] };
        cur.state = d.state;
        cur.lines = [...(cur.lines ?? []), ...(d.lines ?? [])].slice(-2000);
        this.sessions[d.remote] = { ...cur };
        break;
      }
    }
  }

  /** Message threads: peer → messages (oldest first). Bulletins are grouped under their BLN address. */
  threads(): Map<string, APRSMessage[]> {
    const me = this.callsign.toUpperCase();
    const out = new Map<string, APRSMessage[]>();
    for (const m of this.messages) {
      const peer = m.kind === 'bulletin' || m.kind === 'announcement' ? m.dst : m.direction === 'out' ? m.dst : m.src === me ? m.dst : m.src;
      const list = out.get(peer) ?? [];
      list.push(m);
      out.set(peer, list);
    }
    return out;
  }
}

/** Minutes/hours since an ISO time, for "heard 3 min ago". */
export function ago(iso: string | undefined, now = Date.now()): string {
  if (!iso) return '';
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.round(s / 60)}m`;
  if (s < 86400) return `${Math.round(s / 3600)}h`;
  return `${Math.round(s / 86400)}d`;
}
