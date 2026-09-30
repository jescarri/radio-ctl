// Passband arithmetic, identical to store.Transponder.Tune on the server, so
// the satellite console can show the uplink before asking the radio.
import type { Transponder } from './types';

export function isLinear(t: Transponder): boolean {
  return t.type !== 'fm';
}

export function downlinkRange(t: Transponder): [number, number] {
  return [t.downlink_low_hz, t.downlink_high_hz || t.downlink_low_hz];
}

export function tune(t: Transponder, downlinkHz = 0): { uplink: number; downlink: number } {
  const uLow = t.uplink_low_hz;
  const uHigh = t.uplink_high_hz || uLow;
  const [dLow, dHigh] = downlinkRange(t);
  if (t.type === 'fm') return { uplink: uLow, downlink: dLow };
  let d = downlinkHz || Math.floor((dLow + dHigh) / 2);
  d = Math.min(Math.max(d, dLow), dHigh);
  const off = Math.min(d - dLow, uHigh - uLow);
  return t.type === 'linear_inverting' ? { uplink: uHigh - off, downlink: d } : { uplink: uLow + off, downlink: d };
}
