<script lang="ts">
  // APRS map: stations from the station database (live via aprs.station
  // events), OpenStreetMap tiles, track of the selected station.
  import 'leaflet/dist/leaflet.css';
  import L from 'leaflet';
  import { onMount } from 'svelte';
  import type { Radio } from '../../lib/radio.svelte';
  import { ago, type TNCData } from '../../lib/tnc.svelte';
  import type { APRSStation } from '../../lib/types';

  let { data, radio }: { data: TNCData; radio: Radio } = $props();

  let el: HTMLDivElement;
  let map: L.Map | null = null;
  let layer: L.LayerGroup | null = null;
  let trackLayer: L.LayerGroup | null = null;
  let maxAgeH = $state(6);
  let channel = $state<'all' | '0' | '1'>('all');
  let selected = $state<string | null>(null);
  let now = $state(Date.now());

  const visible = $derived(
    Object.values(data.stations)
      .filter((s) => now - Date.parse(s.last_heard) <= maxAgeH * 3600_000)
      .filter((s) => channel === 'all' || String(s.channel) === channel)
      .sort((a, b) => Date.parse(b.last_heard) - Date.parse(a.last_heard)),
  );
  const sel = $derived(selected ? data.stations[selected] : undefined);

  function esc(s: string) {
    return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
  }

  function icon(s: APRSStation) {
    const code = s.symbol?.[1] ?? '·';
    const cls = s.channel === 1 ? 'sub' : 'main';
    return L.divIcon({
      className: 'aprs-icon',
      html: `<span class="sym ${cls}${s.killed ? ' killed' : ''}">${esc(code)}</span><span class="call">${esc(s.call)}</span>`,
      iconSize: [0, 0],
    });
  }

  function draw() {
    if (!map || !layer) return;
    layer.clearLayers();
    for (const s of visible) {
      if (s.lat === undefined || s.lon === undefined) continue;
      const m = L.marker([s.lat, s.lon], { icon: icon(s), title: s.call });
      m.on('click', () => select(s.call));
      m.addTo(layer);
    }
  }

  async function select(call: string) {
    selected = call;
    trackLayer?.clearLayers();
    const r = await radio.api.aprsStation(call, `${maxAgeH}h`).catch(() => null);
    if (!r || !map || !trackLayer) return;
    const pts = r.track.map((p) => [p.lat, p.lon] as [number, number]);
    if (pts.length > 1) L.polyline(pts, { color: '#5aa9ff', weight: 3, opacity: 0.8 }).addTo(trackLayer);
    if (r.station.lat !== undefined && r.station.lon !== undefined) map.panTo([r.station.lat, r.station.lon]);
  }

  onMount(() => {
    map = L.map(el, { worldCopyJump: true }).setView([20, 0], 2);
    L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
      maxZoom: 18,
      attribution: '&copy; OpenStreetMap contributors',
    }).addTo(map);
    layer = L.layerGroup().addTo(map);
    trackLayer = L.layerGroup().addTo(map);
    radio.api
      .station()
      .then((st) => map?.setView([st.lat, st.lon], 9))
      .catch(() => {});
    const t = setInterval(() => (now = Date.now()), 30_000);
    return () => {
      clearInterval(t);
      map?.remove();
      map = null;
    };
  });

  $effect(() => {
    void visible;
    draw();
  });
</script>

<div class="wrap">
  <div class="map" bind:this={el} data-testid="aprs-map"></div>
  <aside>
    <div class="filters">
      <select bind:value={maxAgeH} aria-label="Maximum age">
        <option value={1}>last hour</option>
        <option value={6}>6 hours</option>
        <option value={24}>24 hours</option>
      </select>
      <select bind:value={channel} aria-label="Channel">
        <option value="all">MAIN + SUB</option>
        <option value="0">MAIN</option>
        <option value="1">SUB</option>
      </select>
    </div>
    {#if sel}
      <div class="detail" data-testid="aprs-detail">
        <strong>{sel.call}</strong>
        {#if sel.owner}<span class="muted">object by {sel.owner}</span>{/if}
        <div class="muted">{sel.type} · {sel.channel === 1 ? 'SUB' : 'MAIN'} · {sel.via ? `via ${sel.via}` : 'direct'} · {ago(sel.last_heard, now)} ago · {sel.packets} pkts</div>
        {#if sel.lat !== undefined}<div>{sel.lat?.toFixed(4)}, {sel.lon?.toFixed(4)}{sel.speed_kmh ? ` · ${sel.speed_kmh.toFixed(0)} km/h ${sel.course ?? ''}°` : ''}{sel.altitude_m ? ` · ${sel.altitude_m.toFixed(0)} m` : ''}</div>{/if}
        {#if sel.comment}<div>{sel.comment}</div>{/if}
        {#if sel.status}<div class="muted">status: {sel.status}</div>{/if}
        {#if sel.weather}<div class="muted">{Object.entries(sel.weather).map(([k, v]) => `${k} ${typeof v === 'number' ? v.toFixed(1) : v}`).join(' · ')}</div>{/if}
        <code class="raw">{sel.last_raw}</code>
      </div>
    {/if}
    <ul class="list" data-testid="aprs-stations">
      {#each visible as s (s.call)}
        <li>
          <button class:sel={s.call === selected} onclick={() => select(s.call)}>
            <span class="c">{s.call}</span>
            <span class="muted">{s.channel === 1 ? 'S' : 'M'} · {ago(s.last_heard, now)}</span>
          </button>
        </li>
      {:else}
        <li class="muted">No stations heard yet.</li>
      {/each}
    </ul>
  </aside>
</div>

<style>
  .wrap {
    display: grid;
    grid-template-columns: 1fr 300px;
    gap: 10px;
    min-height: 520px;
  }
  .map {
    border: 1px solid var(--line);
    border-radius: var(--radius);
    min-height: 520px;
  }
  aside {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .filters {
    display: flex;
    gap: 6px;
  }
  select {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 3px 6px;
  }
  .detail {
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 8px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .raw {
    font-size: 11px;
    word-break: break-all;
    color: var(--dim);
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    overflow: auto;
    max-height: 420px;
  }
  .list button {
    width: 100%;
    display: flex;
    justify-content: space-between;
    background: none;
    border: none;
    color: var(--fg);
    padding: 3px 6px;
    cursor: pointer;
    border-radius: 4px;
  }
  .list button:hover,
  .list button.sel {
    background: var(--surface-2);
  }
  .c {
    font-weight: 600;
  }
  .muted {
    color: var(--dim);
    font-size: 12px;
  }
  :global(.aprs-icon) {
    white-space: nowrap;
  }
  :global(.aprs-icon .sym) {
    display: inline-block;
    width: 16px;
    height: 16px;
    line-height: 16px;
    text-align: center;
    border-radius: 50%;
    font-size: 11px;
    font-weight: 700;
    color: #fff;
    background: #0b63ce;
    transform: translate(-8px, -8px);
  }
  :global(.aprs-icon .sym.sub) {
    background: #8e44ad;
  }
  :global(.aprs-icon .sym.killed) {
    opacity: 0.4;
  }
  :global(.aprs-icon .call) {
    position: relative;
    top: -8px;
    left: -4px;
    font-size: 11px;
    font-weight: 600;
    color: #111;
    text-shadow: 0 0 2px #fff, 0 0 2px #fff;
  }
  @media (max-width: 900px) {
    .wrap {
      grid-template-columns: 1fr;
    }
  }
</style>
