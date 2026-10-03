import { describe, expect, it } from 'vitest';
import { ago, TNCData } from './tnc.svelte';
import type { Radio } from './radio.svelte';
import type { APRSMessage } from './types';

const fakeRadio = { subscribe: () => () => {} } as unknown as Radio;

const msg = (over: Partial<APRSMessage>): APRSMessage => ({
  id: 1, t: '2026-10-02T10:00:00Z', direction: 'in', src: 'W1AW', dst: 'XE1ABC', text: 'hi', kind: 'message',
  state: 'received', tries: 0, channel: 0, ...over,
});

describe('TNCData', () => {
  it('threads messages per peer and bulletins per address', () => {
    const d = new TNCData(fakeRadio);
    d.callsign = 'XE1ABC';
    d.messages = [
      msg({ id: 1 }),
      msg({ id: 2, direction: 'out', src: 'XE1ABC', dst: 'W1AW', state: 'sent', tries: 1 }),
      msg({ id: 3, src: 'VE7XYZ', dst: 'BLN1', kind: 'bulletin' }),
    ];
    const th = d.threads();
    expect(th.get('W1AW')?.map((m) => m.id)).toEqual([1, 2]);
    expect(th.get('BLN1')?.map((m) => m.id)).toEqual([3]);
  });

  it('applies live events', () => {
    const d = new TNCData(fakeRadio);
    d.event({ kind: 'aprs.message', data: msg({ id: 7, state: 'received' }) });
    d.event({ kind: 'aprs.message', data: msg({ id: 7, state: 'acked' }) });
    expect(d.messages).toHaveLength(1);
    expect(d.messages[0].state).toBe('acked');
    d.event({ kind: 'aprs.station', data: { call: 'W1AW', last_heard: '', first_heard: '', packets: 1, channel: 0, type: 'position' } });
    expect(d.stations.W1AW.packets).toBe(1);
    d.event({ kind: 'tnc.frame', data: { id: 1, t: '', channel: 0, dir: 'rx', kind: 'UI', text: 'A>B:x' } });
    expect(d.frames).toHaveLength(1);
    d.event({ kind: 'tnc.session', data: { remote: 'W1AW-1', state: 'connected', lines: [{ t: '', dir: 'in', text: 'Welcome' }] } });
    d.event({ kind: 'tnc.session', data: { remote: 'W1AW-1', state: 'connected', lines: [{ t: '', dir: 'out', text: 'LIST' }] } });
    expect(d.sessions['W1AW-1'].lines?.map((l) => l.text)).toEqual(['Welcome', 'LIST']);
  });
});

describe('ago', () => {
  it('formats', () => {
    const now = Date.parse('2026-10-02T10:00:00Z');
    expect(ago('2026-10-02T09:59:30Z', now)).toBe('30s');
    expect(ago('2026-10-02T09:00:00Z', now)).toBe('1h');
    expect(ago(undefined, now)).toBe('');
  });
});
