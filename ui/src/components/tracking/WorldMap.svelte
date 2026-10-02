<script lang="ts">
  import { circle, footprintD, MAP_H, MAP_W, nightD, pathD, project, splitAntimeridian, wrapLon } from '../../lib/geo';
  import type { Look, Position, Station } from '../../lib/types';
  import { worldPaths } from '../../lib/worldmap';

  // Equirectangular world map: land, the night side, the station, every
  // satellite, and the selected one's footprint and ground track (past solid,
  // future dashed). In pick mode a click sets the station.
  //
  // The map fills its box (the parent sizes it) and is centred on the
  // station: when the box is narrower than 2:1 the far side is cropped, and
  // the world repeats either side so the visible part never ends at an edge.
  interface Props {
    positions: Position[];
    selected?: number | null;
    track?: Look[];
    station?: Station | null;
    now: Date;
    picking?: boolean;
    onselect?: (norad: number) => void;
    onpick?: (lat: number, lon: number) => void;
  }
  let { positions, selected = null, track = [], station = null, now, picking = false, onselect, onpick }: Props = $props();

  const world = worldPaths();
  const uid = $props.id();
  let svg = $state<SVGSVGElement>();

  // Map x of the centre (the station's longitude, else Greenwich).
  const cx = $derived(station ? project(station.lat, station.lon)[0] : MAP_W / 2);
  // x of a point, moved by a whole turn into the visible window.
  const near = (x: number) => (x < cx - MAP_W / 2 ? x + MAP_W : x > cx + MAP_W / 2 ? x - MAP_W : x);

  // The night side moves slowly; redraw it once a minute.
  const minute = $derived(Math.floor(now.getTime() / 60_000));
  const night = $derived(nightD(new Date(minute * 60_000)));

  const sel = $derived(positions.find((p) => p.norad_id === selected) ?? null);
  // Filled area and its outline apart: a footprint over a pole is closed
  // along the map edge, which must not be stroked where the world repeats.
  const footprint = $derived(sel ? footprintD({ lat: sel.look.lat, lon: sel.look.lon }, sel.footprint_deg) : '');
  const footprintEdge = $derived(
    sel ? pathD(splitAntimeridian(circle({ lat: sel.look.lat, lon: sel.look.lon }, sel.footprint_deg))) : '',
  );
  const past = $derived(pathD(splitAntimeridian(track.filter((l) => new Date(l.time) <= now))));
  const future = $derived(pathD(splitAntimeridian(track.filter((l) => new Date(l.time) >= now))));
  const qth = $derived(station ? project(station.lat, station.lon) : null);

  const graticule = (() => {
    let d = '';
    for (let lon = -150; lon <= 150; lon += 30) d += `M${lon + 180},0V${MAP_H}`;
    for (let lat = -60; lat <= 60; lat += 30) d += `M0,${90 - lat}H${MAP_W}`;
    return d;
  })();

  function click(e: MouseEvent) {
    if (!picking || !svg) return;
    const ctm = svg.getScreenCTM();
    if (!ctm) return;
    const p = new DOMPoint(e.clientX, e.clientY).matrixTransform(ctm.inverse());
    onpick?.(Math.max(-90, Math.min(90, 90 - p.y)), wrapLon(p.x - 180));
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<svg
  bind:this={svg}
  class="map"
  class:picking
  viewBox="{cx - MAP_W / 2} 0 {MAP_W} {MAP_H}"
  preserveAspectRatio="xMidYMid slice"
  role="img"
  aria-label="World map with satellite positions{sel ? `; ${sel.name} over ${sel.look.lat.toFixed(1)}, ${sel.look.lon.toFixed(1)}` : ''}"
  data-testid="world-map"
  onclick={click}
>
  <g id="world-{uid}">
    <rect width={MAP_W} height={MAP_H} class="sea" />
    <path d={graticule} class="grid" />
    <path d={world.land} class="land" fill-rule="evenodd" />
    <path d={world.borders} class="borders" />
    <path d={night} class="night" />

    {#if footprint}
      <path d={footprint} class="footprint" fill-rule="evenodd" />
      <path d={footprintEdge} class="footprint-edge" />
    {/if}
    {#if past}<path d={past} class="track past" />{/if}
    {#if future}<path d={future} class="track future" />{/if}
  </g>
  <use href="#world-{uid}" x={-MAP_W} />
  <use href="#world-{uid}" x={MAP_W} />

  {#if qth}
    <g class="qth" transform="translate({near(qth[0])},{qth[1]})" data-testid="map-qth">
      <path d="M-2.2,0H2.2M0,-2.2V2.2" />
      <circle r="1.1" />
      <text x="2" y="-1.8">{station?.grid ?? 'QTH'}</text>
    </g>
  {/if}

  {#each positions as p (p.norad_id)}
    {@const [x, y] = project(p.look.lat, p.look.lon)}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <g
      class="sat"
      class:sel={p.norad_id === selected}
      class:visible={p.look.el > 0}
      transform="translate({near(x)},{y})"
      role="button"
      tabindex="-1"
      aria-label="{p.name}{p.look.el > 0 ? ' (in view)' : ''}"
      onclick={(e) => { if (!picking) { e.stopPropagation(); onselect?.(p.norad_id); } }}
      data-testid="map-sat-{p.norad_id}"
    >
      {#if p.norad_id === selected}<circle r="3" class="halo" />{/if}
      <circle r={p.norad_id === selected ? 1.6 : 1.1} />
      <text x="2" y="1.2">{p.name}</text>
    </g>
  {/each}
</svg>

<style>
  .map {
    width: 100%;
    height: 100%;
    display: block;
    background: var(--map-sea);
    border-radius: 6px;
    border: 1px solid var(--line);
    user-select: none;
  }
  .map.picking {
    cursor: crosshair;
    outline: 2px solid var(--accent);
  }
  .sea {
    fill: var(--map-sea);
  }
  .grid {
    stroke: var(--map-grid);
    stroke-width: 0.25;
    fill: none;
  }
  .land {
    fill: var(--map-land);
    stroke: var(--map-border);
    stroke-width: 0.2;
  }
  .borders {
    fill: none;
    stroke: var(--map-border);
    stroke-width: 0.15;
  }
  .night {
    fill: var(--map-night);
    pointer-events: none;
  }
  .footprint {
    fill: color-mix(in srgb, var(--map-sel) 14%, transparent);
  }
  .footprint-edge {
    fill: none;
    stroke: var(--map-sel);
    stroke-width: 0.35;
  }
  .track {
    fill: none;
    stroke: var(--map-sel);
    stroke-width: 0.45;
  }
  .track.future {
    stroke-dasharray: 1.4 1;
    opacity: 0.85;
  }
  .track.past {
    opacity: 0.45;
  }
  .qth path {
    stroke: var(--map-qth);
    stroke-width: 0.5;
  }
  .qth circle {
    fill: var(--map-qth);
  }
  .qth text,
  .sat text {
    font: 600 3.4px var(--font-ui);
    fill: var(--fg);
    paint-order: stroke;
    stroke: var(--map-sea);
    stroke-width: 0.8;
  }
  .qth text {
    fill: var(--map-qth);
  }
  .sat {
    cursor: pointer;
  }
  .sat circle {
    fill: var(--map-sat);
    stroke: var(--map-sea);
    stroke-width: 0.3;
  }
  .sat.visible circle {
    fill: var(--ok);
  }
  .sat.sel circle {
    fill: var(--map-sel);
  }
  .sat .halo {
    fill: none !important;
    stroke: var(--map-sel) !important;
    stroke-width: 0.4 !important;
    animation: pulse 2s ease-in-out infinite;
  }
  .sat.sel text {
    fill: var(--map-sel);
    font-size: 4px;
  }
  @keyframes pulse {
    50% {
      opacity: 0.3;
    }
  }
</style>
