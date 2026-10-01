import { describe, expect, it } from 'vitest';
import { footprintDeg, lookAt } from './replay';
import type { Look } from './types';

const look = (s: number, o: Partial<Look>): Look => ({
  time: new Date(Date.UTC(2026, 0, 1, 0, 0, s)).toISOString(),
  az: 0, el: 0, range_km: 1000, range_rate_kms: 0, lat: 0, lon: 0, alt_km: 500, ...o,
});
const at = (s: number) => Date.UTC(2026, 0, 1, 0, 0, s);

describe('lookAt', () => {
  const pts = [look(0, { el: 0, az: 350, lon: 178 }), look(10, { el: 10, az: 10, lon: -178 }), look(20, { el: 20, az: 30, lon: -170 })];

  it('interpolates between samples', () => {
    const l = lookAt(pts, at(15))!;
    expect(l.el).toBeCloseTo(15);
    expect(l.az).toBeCloseTo(20);
    expect(l.lon).toBeCloseTo(-174);
  });

  it('goes the short way across north and the antimeridian', () => {
    const l = lookAt(pts, at(5))!;
    expect(l.az).toBeCloseTo(0);
    expect(Math.abs(l.lon)).toBeCloseTo(180);
  });

  it('clamps to the ends and handles no samples', () => {
    expect(lookAt(pts, at(-5))).toBe(pts[0]);
    expect(lookAt(pts, at(99))).toBe(pts[2]);
    expect(lookAt([], at(0))).toBeNull();
  });
});

describe('footprintDeg', () => {
  it('matches the server formula', () => {
    expect(footprintDeg(0)).toBe(0);
    expect(footprintDeg(400)).toBeCloseTo(19.78, 2);
  });
});
