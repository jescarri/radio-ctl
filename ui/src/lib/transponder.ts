// Passband arithmetic, identical to store.Transponder.Tune on the server, so
// the satellite console can show the uplink before asking the radio.
import type { Transponder } from './types';

export function isLinear(t: Transponder): boolean {
  return t.type === 'linear' || t.type === 'linear_inverting';
}

/** Receive only: a beacon or telemetry downlink, no uplink. */
export function isBeacon(t: Transponder): boolean {
  return t.type === 'beacon';
}

/** One downlink frequency (FM, simplex or beacon) rather than a passband. */
export function isSingle(t: Transponder): boolean {
  return t.type === 'fm' || t.type === 'beacon' || t.type === 'simplex';
}

/** Half duplex on one receiver (APRS digipeater): uplink through the duplex offset. */
export function isSimplex(t: Transponder): boolean {
  return t.type === 'simplex';
}

/** Data channel (telemetry, packet): recorded in the notes on import. */
export function isData(t: Transponder): boolean {
  return /\(data: /.test(t.notes ?? '');
}

export interface ChannelKind {
  /** short chip text: SSB, FM, CW, DATA */
  chip: string;
  /** what it is: "Linear, inverting", "FM repeater", "Beacon", "Telemetry" */
  label: string;
  /** css class for colouring */
  cls: 'linear' | 'fm' | 'beacon' | 'data';
  transmit: boolean;
}

export function channelKind(t: Transponder): ChannelKind {
  if (t.type === 'linear_inverting') return { chip: 'SSB', label: 'Linear transponder, inverting', cls: 'linear', transmit: true };
  if (t.type === 'linear') return { chip: 'SSB', label: 'Linear transponder', cls: 'linear', transmit: true };
  if (t.type === 'fm') return { chip: 'FM', label: isData(t) ? 'Digipeater / data' : 'FM repeater', cls: isData(t) ? 'data' : 'fm', transmit: true };
  if (t.type === 'simplex') {
    const aprs = /\baprs\b/i.test(`${t.name} ${t.notes ?? ''}`);
    return { chip: aprs ? 'APRS' : 'FM', label: aprs ? 'APRS digipeater (simplex)' : 'FM simplex (half duplex)', cls: aprs || isData(t) ? 'data' : 'fm', transmit: true };
  }
  const what = `${t.name} ${t.notes ?? ''}`;
  if (/\baprs\b/i.test(what)) return { chip: 'APRS', label: 'APRS packet (listen)', cls: 'data', transmit: false };
  if (/\bsstv\b/i.test(what)) return { chip: 'SSTV', label: 'SSTV images (listen)', cls: 'data', transmit: false };
  if (isData(t)) return { chip: 'DATA', label: 'Telemetry (listen)', cls: 'data', transmit: false };
  if (t.downlink_mode === 'CW') return { chip: 'CW', label: 'Beacon (listen)', cls: 'beacon', transmit: false };
  return { chip: t.downlink_mode, label: 'Voice downlink (listen)', cls: 'fm', transmit: false };
}

export function downlinkRange(t: Transponder): [number, number] {
  return [t.downlink_low_hz, t.downlink_high_hz || t.downlink_low_hz];
}

export function tune(t: Transponder, downlinkHz = 0): { uplink: number; downlink: number } {
  const uLow = t.uplink_low_hz;
  const uHigh = t.uplink_high_hz || uLow;
  const [dLow, dHigh] = downlinkRange(t);
  if (isSingle(t)) return { uplink: t.type === 'beacon' ? 0 : uLow, downlink: dLow };
  let d = downlinkHz || Math.floor((dLow + dHigh) / 2);
  d = Math.min(Math.max(d, dLow), dHigh);
  const off = Math.min(d - dLow, uHigh - uLow);
  return t.type === 'linear_inverting' ? { uplink: uHigh - off, downlink: d } : { uplink: uLow + off, downlink: d };
}

/** Speed of light in km/s (range rates are km/s). */
const C = 299_792.458;

/** Frequency heard on the ground from a satellite transmitting hz. */
export function dopplerDown(hz: number, rangeRateKmS: number): number {
  return hz * (1 - rangeRateKmS / C);
}

/** Frequency to transmit so the satellite receives hz. */
export function dopplerUp(hz: number, rangeRateKmS: number): number {
  return hz / (1 - rangeRateKmS / C);
}
