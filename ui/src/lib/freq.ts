// Frequency helpers mirroring the IC-910: its bands, its display format
// (MHz.kHz with 10 Hz resolution, e.g. "145.500.00") and keypad-style entry.

export interface Band {
  name: string;
  low: number;
  high: number;
  home: number; // frequency a band key jumps to by default
}

export const BANDS: Band[] = [
  { name: '2m', low: 144_000_000, high: 148_000_000, home: 145_000_000 },
  { name: '70cm', low: 430_000_000, high: 450_000_000, home: 435_000_000 },
  { name: '23cm', low: 1_240_000_000, high: 1_300_000_000, home: 1_295_000_000 },
];

export function bandOf(hz: number): Band | undefined {
  return BANDS.find((b) => hz >= b.low && hz <= b.high);
}

export function inBand(hz: number): boolean {
  return bandOf(hz) !== undefined;
}

/** One displayed digit and the frequency change one "click" on it makes. */
export interface Digit {
  ch: string;
  place: number; // Hz per unit of this digit; 0 for separators
}

/** The IC-910 display digits: MHz . kHz(3) . 100 Hz + 10 Hz. */
export function freqDigits(hz: number): Digit[] {
  if (!hz) return '---.---.--'.split('').map((ch) => ({ ch, place: 0 }));
  const mhz = Math.floor(hz / 1e6);
  const khz = Math.floor((hz % 1e6) / 1e3);
  const sub = Math.floor((hz % 1e3) / 10);
  const text = `${mhz}.${String(khz).padStart(3, '0')}.${String(sub).padStart(2, '0')}`;
  const places: number[] = [];
  const mhzDigits = String(mhz).length;
  for (let i = mhzDigits - 1; i >= 0; i--) places.push(10 ** (6 + i));
  places.push(0, 100_000, 10_000, 1_000, 0, 100, 10);
  return text.split('').map((ch, i) => ({ ch, place: places[i] }));
}

export function formatFreq(hz: number): string {
  return freqDigits(hz).map((d) => d.ch).join('');
}

/** "145.500 MHz" style for lists and forms. */
export function formatMHz(hz: number, decimals = 4): string {
  return (hz / 1e6).toFixed(decimals);
}

/**
 * Parses keypad entry like the radio's: "145.5" or "145,5" is MHz; digits
 * without a separator are read as MHz then fraction — "1455" = 145.5 MHz,
 * "146940" = 146.940 MHz, "4351" = 435.1 MHz, "12955" = 1295.5 MHz.
 * Returns null when the result is not inside an IC-910 band.
 */
export function parseEntry(buf: string): number | null {
  const s = buf.trim().replace(',', '.');
  if (!/^\d+(\.\d*)?$/.test(s)) return null;
  let mhz: string;
  if (s.includes('.')) {
    mhz = s;
  } else if (s.length <= 3) {
    mhz = s;
  } else {
    const four = Number(s.slice(0, 4));
    const intLen = four >= 1240 && four <= 1300 ? 4 : 3;
    mhz = `${s.slice(0, intLen)}.${s.slice(intLen)}`;
  }
  const hz = Math.round(Number(mhz) * 1e6);
  return inBand(hz) ? hz : null;
}

/**
 * One tuning step up (dir 1) or down (-1): like the radio's dial, the first
 * step snaps to the step grid. Stays inside the current band.
 */
export function stepFreq(hz: number, step: number, dir: 1 | -1): number {
  const next = dir > 0 ? Math.floor(hz / step) * step + step : Math.ceil(hz / step) * step - step;
  const b = bandOf(hz);
  if (!b) return next;
  return Math.min(Math.max(next, b.low), b.high);
}

/** Moves a frequency by delta Hz, clamped to its band. */
export function nudge(hz: number, delta: number): number {
  const b = bandOf(hz);
  const n = hz + delta;
  return b ? Math.min(Math.max(n, b.low), b.high) : n;
}

export const TUNING_STEPS = [10, 50, 100, 1000, 5000, 6250, 10000, 12500, 20000, 25000, 100000];

export function stepLabel(hz: number): string {
  return hz >= 1000 ? `${hz / 1000} kHz` : `${hz} Hz`;
}
