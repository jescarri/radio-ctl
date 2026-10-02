// The world map background: Natural Earth 1:110m land and country borders
// (public domain, via the world-atlas package) as SVG path data in the
// equirectangular units of geo.ts. Bundled, so the map works offline.
import { feature, mesh } from 'topojson-client';
import type { GeometryCollection, Topology } from 'topojson-specification';
import countries from 'world-atlas/countries-110m.json';
import type { Position as GeoPos } from 'geojson';
import { project } from './geo';

type World = Topology<{ countries: GeometryCollection; land: GeometryCollection }>;

const xy = (lon: number, lat: number) => `${(lon + 180).toFixed(2)},${(90 - lat).toFixed(2)}`;

function polyD(pts: [number, number][]): string {
  return pts.map(([lon, lat], i) => `${i ? 'L' : 'M'}${xy(lon, lat)}`).join('') + 'Z';
}

// A filled ring that crosses the antimeridian (e.g. Eurasia through
// Chukotka) is unwrapped to continuous longitudes and drawn twice, shifted by
// 360°; the SVG viewport clips the overhang. Rings that circle a pole
// (Antarctica) already follow the map edge, so they are drawn as they are.
function ringD(ring: GeoPos[]): string {
  const raw = ring.map(([lon, lat]) => [lon, lat] as [number, number]);
  let offset = 0;
  let prev: number | null = null;
  const pts = raw.map(([lon, lat]) => {
    if (prev !== null) {
      const d = lon + offset - prev;
      if (d > 180) offset -= 360;
      else if (d < -180) offset += 360;
    }
    prev = lon + offset;
    return [prev, lat] as [number, number];
  });
  if (offset !== 0) return polyD(raw);
  const lons = pts.map((p) => p[0]);
  let d = polyD(pts);
  if (Math.max(...lons) > 180) d += polyD(pts.map(([lon, lat]) => [lon - 360, lat]));
  if (Math.min(...lons) < -180) d += polyD(pts.map(([lon, lat]) => [lon + 360, lat]));
  return d;
}

// Border lines are only stroked: break them at the antimeridian.
function lineD(line: GeoPos[]): string {
  let d = '';
  let prevLon: number | null = null;
  for (const [lon, lat] of line) {
    const [x, y] = project(lat, lon);
    const jump = prevLon !== null && Math.abs(lon - prevLon) > 180;
    d += `${d === '' || jump ? 'M' : 'L'}${x.toFixed(2)},${y.toFixed(2)}`;
    prevLon = lon;
  }
  return d;
}

let cache: { land: string; borders: string } | null = null;

/** Land (to fill) and internal borders (to stroke). */
export function worldPaths(): { land: string; borders: string } {
  if (cache) return cache;
  const world = countries as unknown as World;
  const land = feature(world, world.objects.land);
  const parts: string[] = [];
  for (const f of land.features) {
    const g = f.geometry;
    const polys = g.type === 'MultiPolygon' ? g.coordinates : g.type === 'Polygon' ? [g.coordinates] : [];
    for (const poly of polys) for (const ring of poly) parts.push(ringD(ring));
  }
  const b = mesh(world, world.objects.countries, (a, c) => a !== c);
  const borders: string[] = [];
  for (const line of b.coordinates) {
    borders.push(lineD(line));
  }
  cache = { land: parts.join(''), borders: borders.join('') };
  return cache;
}
