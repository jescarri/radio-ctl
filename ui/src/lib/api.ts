// REST client for the radio-ctl API. Every call returns parsed JSON or throws
// ApiError carrying the server's message and Hamlib code (e.g. ERJCTED when
// the radio or the transmit interlock refused a command).
import type {
  ApplyResult, AudioState, AudioStatus, CatalogEntry, CatalogFilter, CatalogStatus, ImportResult, Info, OrbitInfo, PassesResponse, Position,
  RadioState, Repeater, Satellite, Simplex, Station, TLE, TrackingStatus, TrackResponse, Transponder, TXState,
  APRSMessage, APRSPosition, APRSStation, TNCFrame, TNCSession, TNCStatus,
} from './types';

export class ApiError extends Error {
  constructor(
    message: string,
    public status: number,
    public code = '',
  ) {
    super(message);
  }
}

export type Fetch = typeof fetch;

export class Api {
  constructor(
    private base = '',
    private fetcher: Fetch = (...a) => fetch(...a),
  ) {}

  async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const init: RequestInit = { method, headers: {} };
    if (body !== undefined) {
      init.body = typeof body === 'string' ? body : JSON.stringify(body);
      (init.headers as Record<string, string>)['Content-Type'] =
        typeof body === 'string' ? (path.startsWith('/api/v1/tle') ? 'text/plain' : 'application/yaml') : 'application/json';
    }
    const res = await this.fetcher(this.base + path, init);
    const text = await res.text();
    let data: unknown = undefined;
    try {
      data = text ? JSON.parse(text) : undefined;
    } catch {
      data = text;
    }
    if (!res.ok) {
      const e = (data ?? {}) as { error?: string; code?: string };
      throw new ApiError(e.error ?? `HTTP ${res.status}`, res.status, e.code);
    }
    return data as T;
  }

  get = <T>(p: string) => this.request<T>('GET', p);
  put = <T>(p: string, b: unknown) => this.request<T>('PUT', p, b);
  post = <T>(p: string, b?: unknown) => this.request<T>('POST', p, b ?? {});
  del = <T>(p: string) => this.request<T>('DELETE', p);

  // Audio and transmit (ADR-0002)
  audio = () => this.get<AudioState>('/api/v1/audio');
  setGate = (band: 'main' | 'sub', mode: 'auto' | 'open') => this.put<AudioStatus>(`/api/v1/audio/gate/${band}`, { mode });
  audioOffer = (sdp: string) =>
    this.post<{ id: string; sdp: string; location: string }>('/api/v1/audio/session', { sdp });
  audioHangup = (id: string) => this.del(`/api/v1/audio/session/${id}`);
  tx = () => this.get<TXState>('/api/v1/tx');
  putTX = (v: { enabled?: boolean; tnc_enabled?: boolean; callsign?: string }) => this.put<TXState>('/api/v1/tx', v);

  // TNC / APRS (ADR-0001)
  tnc = () => this.get<TNCStatus>('/api/v1/tnc');
  putTNC = (v: { enabled?: boolean; profile?: string; main_hz?: number; sub_hz?: number }) => this.put<TNCStatus>('/api/v1/tnc', v);
  tncTune = () => this.post<TNCStatus>('/api/v1/tnc/tune');
  tncLog = () => this.get<{ lines: string[] }>('/api/v1/tnc/log');
  tncFrames = (since = 0, limit = 500) => this.get<{ frames: TNCFrame[] }>(`/api/v1/tnc/frames?since=${since}&limit=${limit}`);
  tncBeacon = (comment: string, symbol?: string) => this.post<TNCFrame>('/api/v1/tnc/beacon', { comment, symbol });
  tncSessions = () => this.get<{ sessions: TNCSession[] }>('/api/v1/tnc/sessions');
  tncConnect = (remote: string, via: string[]) => this.post<TNCSession>('/api/v1/tnc/sessions', { remote, via });
  tncSessionSend = (remote: string, text: string) => this.post(`/api/v1/tnc/sessions/${encodeURIComponent(remote)}/send`, { text });
  tncDisconnect = (remote: string) => this.post(`/api/v1/tnc/sessions/${encodeURIComponent(remote)}/disconnect`);
  tncCloseSession = (remote: string) => this.del(`/api/v1/tnc/sessions/${encodeURIComponent(remote)}`);
  aprsStations = (since = '24h') => this.get<{ stations: APRSStation[] }>(`/api/v1/aprs/stations?since=${since}`);
  aprsStation = (call: string, track = '24h') =>
    this.get<{ station: APRSStation; track: APRSPosition[] }>(`/api/v1/aprs/stations/${encodeURIComponent(call)}?track=${track}`);
  aprsMessages = () => this.get<{ messages: APRSMessage[]; callsign: string }>('/api/v1/aprs/messages');
  aprsSend = (to: string, text: string) => this.post<APRSMessage>('/api/v1/aprs/messages', { to, text });
  aprsCancel = (id: number) => this.del<APRSMessage>(`/api/v1/aprs/messages/${id}`);

  // Radio
  info = () => this.get<Info>('/api/v1/info');
  state = (refresh?: 'true' | 'all') => this.get<RadioState>('/api/v1/state' + (refresh ? `?refresh=${refresh}` : ''));
  setVFO = (vfo: string) => this.put('/api/v1/vfo', { vfo });
  setFreq = (vfo: string, hz: number) => this.put('/api/v1/freq', { vfo, hz: Math.round(hz) });
  setMode = (vfo: string, mode: string, narrow?: boolean) =>
    this.put('/api/v1/mode', narrow ? { vfo, mode, width_hz: 1 } : { vfo, mode });
  setLevel = (name: string, value: number) => this.put(`/api/v1/levels/${name}`, { value });
  setFunc = (name: string, on: boolean) => this.put(`/api/v1/funcs/${name}`, { on });
  setRepeater = (vfo: string, r: { shift?: string; offset_hz?: number; tone_mode?: string; tone_hz?: number; tsql_hz?: number }) =>
    this.put('/api/v1/repeater', { vfo, ...r });
  setTuningStep = (hz: number) => this.put('/api/v1/tuning-step', { hz });
  setAGC = (value: string) => this.put('/api/v1/agc', { value });
  vfoOp = (op: string) => this.post('/api/v1/vfo-op', { op });
  memWrite = (ch: number) => this.put(`/api/v1/memory/${ch}`, {});
  memRecall = (ch: number) => this.post(`/api/v1/memory/${ch}/recall`);
  memClear = (ch: number) => this.del(`/api/v1/memory/${ch}?confirm=true`);

  // Catalog
  satellites = () => this.get<Satellite[]>('/api/v1/satellites');
  createSatellite = (s: Satellite) => this.post<Satellite>('/api/v1/satellites', s);
  updateSatellite = (id: number, s: Satellite) => this.put<Satellite>(`/api/v1/satellites/${id}`, s);
  deleteSatellite = (id: number) => this.del(`/api/v1/satellites/${id}`);
  addTransponder = (id: number, t: Transponder) => this.post<Satellite>(`/api/v1/satellites/${id}/transponders`, t);
  updateTransponder = (id: number, tid: number, t: Transponder) =>
    this.put<Satellite>(`/api/v1/satellites/${id}/transponders/${tid}`, t);
  applyTransponder = (id: number, tid: number, downlinkHz?: number) =>
    this.post<ApplyResult>(`/api/v1/satellites/${id}/transponders/${tid}/apply`, downlinkHz ? { downlink_hz: downlinkHz } : {});
  tuneTransponder = (id: number, tid: number, downlinkHz: number) =>
    this.post<{ uplink_hz: number; downlink_hz: number }>(`/api/v1/satellites/${id}/transponders/${tid}/tune`, { downlink_hz: downlinkHz });

  repeaters = () => this.get<Repeater[]>('/api/v1/repeaters');
  suggestRepeater = (hz: number) =>
    this.get<{ shift: string; offset_hz: number }>(`/api/v1/repeaters/suggest?output_hz=${Math.round(hz)}`);
  createRepeater = (r: Repeater) => this.post<Repeater>('/api/v1/repeaters', r);
  updateRepeater = (id: number, r: Repeater) => this.put<Repeater>(`/api/v1/repeaters/${id}`, r);
  deleteRepeater = (id: number) => this.del(`/api/v1/repeaters/${id}`);
  applyRepeater = (id: number, memory?: number) =>
    this.post<ApplyResult>(`/api/v1/repeaters/${id}/apply`, memory ? { memory_channel: memory } : {});

  simplex = () => this.get<Simplex[]>('/api/v1/simplex');
  createSimplex = (x: Simplex) => this.post<Simplex>('/api/v1/simplex', x);
  deleteSimplex = (id: number) => this.del(`/api/v1/simplex/${id}`);
  applySimplex = (id: number) => this.post<ApplyResult>(`/api/v1/simplex/${id}/apply`);

  settings = () => this.get<Record<string, unknown>>('/api/v1/settings');
  putSettings = (v: Record<string, unknown>) => this.put<Record<string, unknown>>('/api/v1/settings', v);
  exportYAML = async () => {
    const res = await this.fetcher(this.base + '/api/v1/export');
    if (!res.ok) throw new ApiError(`export failed: HTTP ${res.status}`, res.status);
    return res.text();
  };
  importYAML = (yaml: string, mode: 'merge' | 'replace') =>
    this.request<ImportResult>('POST', `/api/v1/import?mode=${mode}`, yaml);

  // Satellite tracking
  station = () => this.get<Station>('/api/v1/station');
  putStation = (s: Station) => this.put<Station>('/api/v1/station', s);
  setFavorite = (id: number, favorite: boolean) => this.put<Satellite>(`/api/v1/satellites/${id}/favorite`, { favorite });

  catalog = (f: CatalogFilter = {}) => {
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(f)) {
      if (v === undefined || v === '' || v === false) continue;
      q.set(k, v === true ? '1' : String(v));
    }
    return this.get<{ total: number; offset: number; satellites: CatalogEntry[] }>(`/api/v1/catalog?${q}`);
  };
  catalogChannels = (norad: number) =>
    this.get<{ norad_id: number; name: string; transponders: Transponder[]; skipped?: string[] }>(`/api/v1/catalog/${norad}/channels`);
  catalogEntry = (norad: number) => this.get<CatalogEntry>(`/api/v1/catalog/${norad}`);
  catalogStatus = () => this.get<CatalogStatus>('/api/v1/catalog/status');
  syncCatalog = (what: 'all' | 'catalog' | 'tle' = 'all') =>
    this.post<{ status: CatalogStatus }>(`/api/v1/catalog/sync?what=${what}`);
  addFromCatalog = (norad: number, replace = false) =>
    this.post<{ satellite: Satellite; created: boolean; skipped?: string[]; tle: string }>(
      `/api/v1/catalog/${norad}/add${replace ? '?replace=1' : ''}`,
    );

  tle = (norad: number) => this.get<TLE>(`/api/v1/tle/${norad}`);
  putTLE = (text: string) => this.put<TLE>('/api/v1/tle', text);
  deleteTLE = (norad: number) => this.del(`/api/v1/tle/${norad}`);

  passes = (o: { hours?: number; min_el?: number; norad?: number[]; favorites?: boolean } = {}) => {
    const q = new URLSearchParams();
    if (o.hours) q.set('hours', String(o.hours));
    if (o.min_el !== undefined) q.set('min_el', String(o.min_el));
    if (o.norad?.length) q.set('norad', o.norad.join(','));
    if (o.favorites) q.set('favorites', '1');
    return this.get<PassesResponse>(`/api/v1/passes?${q}`);
  };
  positions = (norad?: number[]) =>
    this.get<{ time: string; has_station: boolean; positions: Position[] }>(
      '/api/v1/positions' + (norad?.length ? `?norad=${norad.join(',')}` : ''),
    );
  orbit = (norad: number) => this.get<OrbitInfo>(`/api/v1/orbit/${norad}`);
  track = (norad: number, pass = false) => this.get<TrackResponse>(`/api/v1/orbit/${norad}/track${pass ? '?pass=1' : ''}`);
  /** Samples between two times (a pass replay). */
  trackRange = (norad: number, from: Date, to: Date, stepS = 5) =>
    this.get<TrackResponse>(
      `/api/v1/orbit/${norad}/track?${new URLSearchParams({ from: from.toISOString(), to: to.toISOString(), step: `${stepS}s` })}`,
    );

  tracking = () => this.get<TrackingStatus>('/api/v1/tracking');
  startTracking = (c: { satellite_id: number; transponder_id: number; downlink_hz?: number; stop_at_los?: boolean }) =>
    this.post<TrackingStatus>('/api/v1/tracking', c);
  tuneTracking = (downlinkHz: number) => this.put<TrackingStatus>('/api/v1/tracking', { downlink_hz: Math.round(downlinkHz) });
  resumeTracking = () => this.post<TrackingStatus>('/api/v1/tracking/resume');
  syncTracking = () => this.post<TrackingStatus>('/api/v1/tracking/sync');
  stopTracking = () => this.del<TrackingStatus>('/api/v1/tracking');
}

export const api = new Api();
