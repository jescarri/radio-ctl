import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AudioLink, meterPct, PttDriver } from './audio.svelte';
import { Radio } from './radio.svelte';
import type { Api } from './api';

describe('meterPct', () => {
  it('maps -60..0 dBFS onto the bar', () => {
    expect(meterPct(-120)).toBe(0);
    expect(meterPct(-60)).toBe(0);
    expect(meterPct(-30)).toBe(50);
    expect(meterPct(0)).toBe(100);
    expect(meterPct(6)).toBe(100);
    expect(meterPct(undefined)).toBe(0);
  });
});

describe('PttDriver', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('heartbeats every 100 ms while held and releases once', () => {
    const sent: { ptt: boolean; seq: number }[] = [];
    const d = new PttDriver((m) => sent.push(JSON.parse(m)));
    d.down();
    d.down(); // idempotent while held
    expect(sent).toEqual([{ ptt: true, seq: 1 }]);
    vi.advanceTimersByTime(350);
    expect(sent.filter((m) => m.ptt)).toHaveLength(4);
    d.up();
    d.up();
    expect(sent.at(-1)).toEqual({ ptt: false, seq: 5 });
    expect(sent.filter((m) => !m.ptt)).toHaveLength(1);
    vi.advanceTimersByTime(1000);
    expect(sent).toHaveLength(5); // no heartbeats after release
  });
});

describe('AudioLink', () => {
  it('refuses PTT until connected with a microphone', () => {
    const l = new AudioLink({} as Api);
    l.pttDown();
    expect(l.tx).toBe('denied');
    expect(l.txReason).toMatch(/not connected/);
  });

  it('satellite preset mutes SUB and restores it', () => {
    const l = new AudioLink({} as Api);
    l.toggleMute(0); // MAIN muted by the operator
    l.setSatPreset(true);
    expect(l.bands[0].muted).toBe(false);
    expect(l.bands[1].muted).toBe(true);
    l.setSatPreset(false);
    expect(l.bands[0].muted).toBe(true);
    expect(l.bands[1].muted).toBe(false);
  });
});

describe('Radio audio/tx messages', () => {
  it('keeps the hub status and the arbiter state', () => {
    const r = new Radio({ state: async () => ({}) } as unknown as Api, () => ({}) as WebSocket);
    r.receive({ type: 'hello', data: { info: {}, state: { bands: {} }, audio: { enabled: true, webrtc: true }, tx: { available: true, allow_transmit: false } } });
    expect(r.audio?.webrtc).toBe(true);
    r.receive({ type: 'audio', data: { running: true, bands: [{ band: 'main' }, { band: 'sub' }] } });
    expect(r.audio?.status?.running).toBe(true);
    expect(r.audio?.webrtc).toBe(true);
    r.receive({ type: 'tx', data: { available: true, allow_transmit: true, ready: true } });
    expect(r.tx?.ready).toBe(true);
  });
});
