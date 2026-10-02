// Test helpers: a Radio wired to a fake API (every method a vi.fn).
import { vi } from 'vitest';
import type { Api } from './api';
import { Radio } from './radio.svelte';
import type { RadioState } from './types';

export function sampleState(): RadioState {
  return {
    current_vfo: 'Main', band: 'Main',
    bands: {
      Main: { freq_hz: 146_940_000, mode: 'FM', width_hz: 15000, narrow: false, offset_hz: 600000, tone_hz: 88.5, tone_on: false, tsql_on: false },
      Sub: { freq_hz: 435_300_000, mode: 'USB', width_hz: 2300, narrow: false, tone_on: false, tsql_on: false },
    },
    split: false, tx_vfo: 'None', sat_mode: false, bandscope: false, ptt: false, squelch_open: false,
    smeter_raw: 16, smeter_db: -52, levels: { AF: 0.19, SQL: 0.51 }, funcs: { NB: false }, agc: 2,
    transmit_enabled: false, updated: '',
  };
}

export function fakeApi(): Api & Record<string, ReturnType<typeof vi.fn>> {
  const ok = () => vi.fn().mockResolvedValue({});
  return {
    state: vi.fn().mockResolvedValue(sampleState()),
    setVFO: ok(), setFreq: ok(), setMode: ok(), setLevel: ok(), setFunc: ok(), setRepeater: ok(),
    setTuningStep: ok(), setAGC: ok(), vfoOp: ok(), memWrite: ok(), memRecall: ok(), memClear: ok(),
    suggestRepeater: vi.fn().mockResolvedValue({ shift: '+', offset_hz: 600000 }),
    createRepeater: vi.fn().mockImplementation(async (r) => ({ ...r, id: 7 })),
    updateRepeater: ok(), repeaters: vi.fn().mockResolvedValue([]), applyRepeater: ok(),
    satellites: vi.fn().mockResolvedValue([]), settings: vi.fn().mockResolvedValue({}), putSettings: ok(),
    catalog: vi.fn().mockResolvedValue({ total: 0, offset: 0, satellites: [] }),
    catalogStatus: vi.fn().mockResolvedValue(null), syncCatalog: ok(), addFromCatalog: ok(),
    station: vi.fn().mockRejectedValue(new Error('no station')), putStation: vi.fn().mockImplementation(async (s) => ({ ...s, grid: 'EK09kk' })),
    passes: vi.fn().mockResolvedValue({ passes: [], unavailable: {} }),
    positions: vi.fn().mockResolvedValue({ positions: [] }), orbit: ok(), track: vi.fn().mockResolvedValue({ points: [] }),
    tracking: ok(), startTracking: ok(), stopTracking: ok(), tuneTracking: ok(), resumeTracking: ok(),
    tle: vi.fn().mockRejectedValue(new Error('no tle')), putTLE: ok(), setFavorite: ok(), updateTransponder: ok(),
    catalogChannels: vi.fn().mockRejectedValue(new Error('not in catalog')),
  } as unknown as Api & Record<string, ReturnType<typeof vi.fn>>;
}

export function testRadio() {
  const api = fakeApi();
  const radio = new Radio(api, () => ({}) as WebSocket);
  radio.connected = true;
  radio.info = { model: 'IC-910', version: 't', device: 'fake', baud: 19200, read_only: false, transmit_enabled: false };
  radio.state = sampleState();
  return { radio, api };
}
