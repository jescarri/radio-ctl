import { describe, expect, it } from 'vitest';
import { bandOf, formatFreq, freqDigits, nudge, parseEntry, stepFreq } from './freq';

describe('display', () => {
  it('formats like the IC-910 LCD', () => {
    expect(formatFreq(146_940_000)).toBe('146.940.00');
    expect(formatFreq(1_295_123_450)).toBe('1295.123.45');
    expect(formatFreq(0)).toBe('---.---.--');
  });
  it('gives each digit its tuning weight', () => {
    const places = freqDigits(145_500_000).map((d) => d.place);
    expect(places).toEqual([1e8, 1e7, 1e6, 0, 1e5, 1e4, 1e3, 0, 100, 10]);
  });
});

describe('keypad entry', () => {
  it.each([
    ['145.5', 145_500_000],
    ['145,5', 145_500_000],
    ['1455', 145_500_000],
    ['146940', 146_940_000],
    ['4351', 435_100_000],
    ['435.795', 435_795_000],
    ['12955', 1_295_500_000],
    ['145', 145_000_000],
    ['146.52', 146_520_000],
  ])('%s -> %d', (buf, hz) => expect(parseEntry(buf)).toBe(hz));

  it.each(['28.4', '100', '', 'abc', '145.5.5', '1455x'])('rejects %j', (buf) => expect(parseEntry(buf)).toBeNull());
});

describe('tuning', () => {
  it('snaps to the step grid first, like the dial', () => {
    expect(stepFreq(145_503_000, 5000, 1)).toBe(145_505_000);
    expect(stepFreq(145_503_000, 5000, -1)).toBe(145_500_000);
    expect(stepFreq(145_500_000, 12500, 1)).toBe(145_512_500);
  });
  it('stays inside the band', () => {
    expect(stepFreq(148_000_000, 5000, 1)).toBe(148_000_000);
    expect(nudge(144_000_500, -1000)).toBe(144_000_000);
    expect(bandOf(435e6)?.name).toBe('70cm');
  });
});
