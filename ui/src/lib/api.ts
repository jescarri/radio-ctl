// REST client for the radio-ctl API. Every call returns parsed JSON or throws
// ApiError carrying the server's message and Hamlib code (e.g. ERJCTED when
// the radio or the transmit interlock refused a command).
import type {
  ApplyResult, ImportResult, Info, RadioState, Repeater, Satellite, Simplex, Transponder,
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
        typeof body === 'string' ? 'application/yaml' : 'application/json';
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
}

export const api = new Api();
