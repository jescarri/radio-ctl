// Map and sky geometry for the tracking console: an equirectangular world map
// in SVG user units (1 unit = 1 degree: x = lon + 180, y = 90 - lat), the
// visibility footprint, ground tracks split at the antimeridian, the
// day/night terminator and polar (az/el) sky-plot coordinates.

export const MAP_W = 360;
export const MAP_H = 180;

const RAD = Math.PI / 180;

export interface LatLon {
  lat: number;
  lon: number;
}

export function project(lat: number, lon: number): [number, number] {
  return [wrapLon(lon) + 180, 90 - lat];
}

export function wrapLon(lon: number): number {
  let l = ((lon + 180) % 360 + 360) % 360 - 180;
  if (l === -180 && lon > 0) l = 180;
  return l;
}

/** Splits a lat/lon polyline wherever it jumps across the antimeridian, so
 * each piece can be drawn without a line across the whole map. */
export function splitAntimeridian(points: LatLon[]): LatLon[][] {
  const out: LatLon[][] = [];
  let cur: LatLon[] = [];
  for (const p of points) {
    const q = { lat: p.lat, lon: wrapLon(p.lon) };
    const prev = cur[cur.length - 1];
    if (prev && Math.abs(q.lon - prev.lon) > 180) {
      // Interpolate the crossing so both pieces reach the map edge.
      const east = prev.lon > 0;
      const lon2 = q.lon + (east ? 360 : -360);
      const f = ((east ? 180 : -180) - prev.lon) / (lon2 - prev.lon);
      const lat = prev.lat + f * (q.lat - prev.lat);
      cur.push({ lat, lon: east ? 180 : -180 });
      out.push(cur);
      cur = [{ lat, lon: east ? -180 : 180 }];
    }
    cur.push(q);
  }
  if (cur.length) out.push(cur);
  return out;
}

/** SVG path data for a set of polylines. */
export function pathD(pieces: LatLon[][], close = false): string {
  return pieces
    .filter((p) => p.length > 1)
    .map((p) => p.map((q, i) => {
      const [x, y] = project(q.lat, q.lon);
      return `${i ? 'L' : 'M'}${x.toFixed(2)},${y.toFixed(2)}`;
    }).join('') + (close ? 'Z' : ''))
    .join(' ');
}

/** Points on the small circle of angular radius radiusDeg around a point
 * (the area that sees a satellite above the horizon). */
export function circle(center: LatLon, radiusDeg: number, steps = 90): LatLon[] {
  const lat0 = center.lat * RAD;
  const lon0 = center.lon * RAD;
  const r = radiusDeg * RAD;
  const pts: LatLon[] = [];
  for (let i = 0; i <= steps; i++) {
    const b = (i / steps) * 2 * Math.PI;
    const lat = Math.asin(Math.sin(lat0) * Math.cos(r) + Math.cos(lat0) * Math.sin(r) * Math.cos(b));
    const lon = lon0 + Math.atan2(Math.sin(b) * Math.sin(r) * Math.cos(lat0), Math.cos(r) - Math.sin(lat0) * Math.sin(lat));
    pts.push({ lat: lat / RAD, lon: wrapLon(lon / RAD) });
  }
  return pts;
}

/** Footprint outline as SVG path data. A footprint that wraps a pole is
 * closed along the map's top or bottom edge so it can be filled. */
export function footprintD(center: LatLon, radiusDeg: number): string {
  const pts = circle(center, radiusDeg);
  const coversPole = Math.abs(center.lat) + radiusDeg > 90;
  if (!coversPole) {
    const pieces = splitAntimeridian(pts);
    if (pieces.length === 1) return pathD(pieces, true);
    // The ring starts mid-piece: its last piece continues its first.
    if (pieces.length > 2) pieces[0] = [...pieces.pop()!, ...pieces[0]];
    // Crosses the antimeridian: draw the two halves, each closed on its edge.
    return pieces.map((p) => pathD([p], true)).join(' ');
  }
  // Sort around the pole by longitude and close through the pole's edge.
  const sorted = [...pts].sort((a, b) => a.lon - b.lon);
  const edge = center.lat > 0 ? 90 : -90;
  const ring: LatLon[] = [{ lat: edge, lon: -180 }, { lat: sorted[0].lat, lon: -180 }, ...sorted,
    { lat: sorted[sorted.length - 1].lat, lon: 180 }, { lat: edge, lon: 180 }];
  return pathD([ring], true);
}

/** Great-circle distance in degrees of arc. */
export function arcDeg(a: LatLon, b: LatLon): number {
  const d = Math.sin(a.lat * RAD) * Math.sin(b.lat * RAD) +
    Math.cos(a.lat * RAD) * Math.cos(b.lat * RAD) * Math.cos((a.lon - b.lon) * RAD);
  return Math.acos(Math.min(1, Math.max(-1, d))) / RAD;
}

/** The point where the sun is overhead (low-precision almanac, ~0.1°). */
export function subsolar(t: Date): LatLon {
  const n = t.getTime() / 86_400_000 - 10957.5; // days since J2000.0
  const L = (280.46 + 0.9856474 * n) % 360;
  const g = ((357.528 + 0.9856003 * n) % 360) * RAD;
  const lambda = (L + 1.915 * Math.sin(g) + 0.02 * Math.sin(2 * g)) * RAD;
  const eps = (23.439 - 0.0000004 * n) * RAD;
  const dec = Math.asin(Math.sin(eps) * Math.sin(lambda));
  const ra = Math.atan2(Math.cos(eps) * Math.sin(lambda), Math.cos(lambda)) / RAD;
  const gmst = (280.46061837 + 360.98564736629 * n) % 360;
  return { lat: dec / RAD, lon: wrapLon(ra - gmst) };
}

/** The night side of the Earth as SVG path data. */
export function nightD(t: Date): string {
  const sun = subsolar(t);
  const dec = (Math.abs(sun.lat) < 0.01 ? 0.01 : sun.lat) * RAD;
  const pts: LatLon[] = [];
  for (let lon = -180; lon <= 180; lon += 2) {
    const lat = Math.atan(-Math.cos((lon - sun.lon) * RAD) / Math.tan(dec)) / RAD;
    pts.push({ lat, lon });
  }
  // Sun north of the equator: the south pole is in darkness.
  const pole = sun.lat > 0 ? -90 : 90;
  return pathD([[{ lat: pole, lon: -180 }, ...pts, { lat: pole, lon: 180 }]], true);
}

/** Sky-plot position: el 90° in the centre, the horizon at radius r. */
export function polar(az: number, el: number, r: number, cx = 0, cy = 0): [number, number] {
  const d = (r * (90 - Math.max(0, el))) / 90;
  return [cx + d * Math.sin(az * RAD), cy - d * Math.cos(az * RAD)];
}

const COMPASS = ['N', 'NNE', 'NE', 'ENE', 'E', 'ESE', 'SE', 'SSE', 'S', 'SSW', 'SW', 'WSW', 'W', 'WNW', 'NW', 'NNW'];

export function compass(az: number): string {
  return COMPASS[Math.round((((az % 360) + 360) % 360) / 22.5) % 16];
}

/** "12:34" countdown / duration, "1:02:03" past an hour. */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = String(s % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${sec}` : `${m}:${sec}`;
}

/** Maidenhead locator of a position (6 characters), like the server's. */
export function grid(lat: number, lon: number): string {
  const x = Math.min(Math.max(lon + 180, 0), 359.9999999);
  const y = Math.min(Math.max(lat + 90, 0), 179.9999999);
  return (
    String.fromCharCode(65 + Math.floor(x / 20), 65 + Math.floor(y / 10)) +
    String(Math.floor(x / 2) % 10) + String(Math.floor(y) % 10) +
    String.fromCharCode(97 + Math.floor((x % 2) * 12), 97 + Math.floor((y % 1) * 24))
  );
}

/** "+8.089 kHz" style Doppler shift. */
export function shift(hz: number | undefined): string {
  if (hz === undefined) return '';
  const k = hz / 1000;
  return `${k > 0 ? '+' : k < 0 ? '−' : '±'}${Math.abs(k).toFixed(3)} kHz`;
}
