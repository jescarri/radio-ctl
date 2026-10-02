// Pass replay ("prediction"): the satellite at any moment of a sampled track,
// so the map, sky plot and antenna display can be stepped or played through a
// pass ahead of (or after) real time, as Orbitron does.
import type { Look } from './types';
import { wrapLon } from './geo';

const EARTH_RADIUS_KM = 6378.137;

/** Angular radius of the area that sees a satellite at altKm (as the server's). */
export function footprintDeg(altKm: number): number {
  return altKm > 0 ? (Math.acos(EARTH_RADIUS_KM / (EARTH_RADIUS_KM + altKm)) * 180) / Math.PI : 0;
}

// Shortest signed angular difference b − a in (−180, 180].
function dAngle(a: number, b: number): number {
  return ((((b - a) % 360) + 540) % 360) - 180;
}

/** The look at time t (ms), interpolated between the samples around it;
 * clamped to the first / last sample, null without samples. Longitude and
 * azimuth are interpolated the short way round. */
export function lookAt(points: Look[], t: number): Look | null {
  if (!points.length) return null;
  const ts = (p: Look) => Date.parse(p.time);
  if (t <= ts(points[0])) return points[0];
  const last = points[points.length - 1];
  if (t >= ts(last)) return last;
  let lo = 0;
  let hi = points.length - 1;
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1;
    if (ts(points[mid]) <= t) lo = mid;
    else hi = mid;
  }
  const a = points[lo];
  const b = points[hi];
  const t0 = ts(a);
  const f = (t - t0) / (ts(b) - t0 || 1);
  const lin = (x: number, y: number) => x + (y - x) * f;
  return {
    time: new Date(t).toISOString(),
    az: (((a.az + dAngle(a.az, b.az) * f) % 360) + 360) % 360,
    el: lin(a.el, b.el),
    range_km: lin(a.range_km, b.range_km),
    range_rate_kms: lin(a.range_rate_kms, b.range_rate_kms),
    lat: lin(a.lat, b.lat),
    lon: wrapLon(a.lon + dAngle(a.lon, b.lon) * f),
    alt_km: lin(a.alt_km, b.alt_km),
  };
}
