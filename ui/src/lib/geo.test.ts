import { describe, expect, it } from 'vitest';
import {
  arcDeg, circle, clock, compass, footprintD, grid, nightD, pathD, polar, project, shift, splitAntimeridian, subsolar,
  wrapLon,
} from './geo';

describe('projection', () => {
  it('maps lat/lon to equirectangular units', () => {
    expect(project(0, 0)).toEqual([180, 90]);
    expect(project(90, -180)).toEqual([0, 0]);
    expect(project(-90, 180)).toEqual([360, 180]);
    expect(wrapLon(190)).toBe(-170);
    expect(wrapLon(-190)).toBe(170);
  });

  it('splits ground tracks at the antimeridian', () => {
    const pieces = splitAntimeridian([
      { lat: 10, lon: 170 }, { lat: 12, lon: 178 }, { lat: 14, lon: -176 }, { lat: 16, lon: -170 },
    ]);
    expect(pieces).toHaveLength(2);
    expect(pieces[0].at(-1)!.lon).toBe(180);
    expect(pieces[1][0].lon).toBe(-180);
    // The crossing latitude is interpolated (178 → 184 crosses at 1/3).
    expect(pieces[0].at(-1)!.lat).toBeCloseTo(12.667, 2);
    expect(pathD(pieces)).not.toContain('NaN');
  });
});

describe('footprint', () => {
  it('is a circle of the given radius', () => {
    const c = { lat: 19.4, lon: -99.1 };
    for (const p of circle(c, 20, 36)) expect(arcDeg(c, p)).toBeCloseTo(20, 6);
  });

  it('draws over the poles and across the antimeridian', () => {
    expect(footprintD({ lat: 80, lon: 0 }, 20)).toMatch(/^M.*Z$/);
    const d = footprintD({ lat: 0, lon: 175 }, 20);
    expect(d.split('M')).toHaveLength(3); // two closed halves
    expect(d).not.toContain('NaN');
  });
});

describe('sun', () => {
  it('puts the sun over the tropics at the solstices', () => {
    const june = subsolar(new Date('2026-06-21T12:00:00Z'));
    expect(june.lat).toBeCloseTo(23.44, 0);
    expect(Math.abs(june.lon)).toBeLessThan(3); // noon UTC ≈ Greenwich
    const dec = subsolar(new Date('2026-12-21T00:00:00Z'));
    expect(dec.lat).toBeCloseTo(-23.44, 0);
    expect(Math.abs(Math.abs(dec.lon) - 180)).toBeLessThan(3);
  });

  it('draws the night side', () => {
    const d = nightD(new Date('2026-09-30T12:00:00Z'));
    expect(d.startsWith('M')).toBe(true);
    expect(d).not.toContain('NaN');
  });
});

describe('sky plot and formatting', () => {
  it('maps az/el to polar coordinates', () => {
    expect(polar(0, 90, 100).map((v) => v + 0)).toEqual([0, 0]);
    const [x, y] = polar(90, 0, 100);
    expect(x).toBeCloseTo(100);
    expect(y).toBeCloseTo(0);
    const [, ys] = polar(180, 45, 100);
    expect(ys).toBeCloseTo(50);
  });

  it('formats', () => {
    expect(compass(0)).toBe('N');
    expect(compass(359)).toBe('N');
    expect(compass(225)).toBe('SW');
    expect(clock(65)).toBe('1:05');
    expect(clock(3725)).toBe('1:02:05');
    expect(clock(-3)).toBe('0:00');
    expect(shift(8089)).toBe('+8.089 kHz');
    expect(shift(-2710)).toBe('−2.710 kHz');
    expect(grid(19.4326, -99.1332)).toBe('EK09kk');
    expect(grid(51.5, -0.12)).toBe('IO91wm');
  });
});
