<script lang="ts">
  import { untrack } from 'svelte';
  import { clock, compass } from '../../lib/geo';
  import type { Look, Pass } from '../../lib/types';

  // Where to point: azimuth and elevation counters, a compass needle and an
  // elevation gauge, updated every second (from the tracker while it runs).
  // Below the horizon it shows where the satellite will rise.
  interface Props {
    look: Look | null;
    pass: Pass | null;
    now: Date;
    /** Values come from the running tracker. */
    live: boolean;
    /** Values are a pass prediction, not real time. */
    predict?: boolean;
  }
  let { look, pass, now, live, predict = false }: Props = $props();

  // Trend from the previous sample (rising / setting).
  let prev: { t: string; el: number } | null = null;
  let trend = $state<'up' | 'down' | ''>('');
  $effect(() => {
    const l = look;
    if (!l) {
      prev = null;
      trend = '';
      return;
    }
    if (prev && prev.t !== l.time) {
      const d = l.el - prev.el;
      trend = Math.abs(d) < 0.005 ? trend : d > 0 ? 'up' : 'down';
    }
    prev = { t: l.time, el: l.el };
  });

  const up = $derived(!!look && look.el > 0);
  const aosIn = $derived(pass ? (Date.parse(pass.aos) - now.getTime()) / 1000 : 0);
  // The needle points at the satellite in view, else at the AOS azimuth.
  const needleAz = $derived(up ? look!.az : pass && aosIn > 0 ? pass.aos_az : (look?.az ?? 0));
  // Turn the needle the short way across north (359° → 1° is +2°, not −358°).
  let needleRot = $state(0);
  $effect(() => {
    const target = needleAz;
    untrack(() => {
      const d = ((((target - needleRot) % 360) + 540) % 360) - 180;
      needleRot += d;
    });
  });
  const elFrac = $derived(look ? Math.max(0, Math.min(90, look.el)) / 90 : 0);
  const fmt = (v: number, w: number) => v.toFixed(1).padStart(w, '!'); // '!' = blank segment in DSEG
</script>

<div class="azel" class:live class:up data-testid="azel">
  <div class="head">
    <span class="title">ANTENNA</span>
    {#if live}<span class="badge live" data-testid="azel-live">● LIVE</span>{/if}
    {#if predict}<span class="badge predict" data-testid="azel-predict">PREDICTION</span>{/if}
    {#if up}<span class="badge inview">IN VIEW</span>{/if}
  </div>

  <div class="counters">
    <div class="counter">
      <span class="lbl">AZ</span>
      <span class="num" data-testid="az-value" aria-label="Azimuth {look ? look.az.toFixed(1) : '—'} degrees">
        {look ? fmt(look.az, 5) : '---.-'}</span><span class="deg">°</span>
      <span class="sub">{look ? compass(look.az) : ''}</span>
    </div>
    <div class="counter">
      <span class="lbl">EL</span>
      <span class="num" class:neg={!!look && look.el <= 0} data-testid="el-value"
        aria-label="Elevation {look ? look.el.toFixed(1) : '—'} degrees">
        {look ? fmt(look.el, 5) : '--.-'}</span><span class="deg">°</span>
      <span class="sub trend {trend}" data-testid="el-trend">
        {trend === 'up' ? '▲ rising' : trend === 'down' ? '▼ setting' : ''}
      </span>
    </div>
  </div>

  <div class="gauges">
    <svg viewBox="-50 -50 100 100" class="dial" role="img"
      aria-label={up ? `Pointing ${look!.az.toFixed(0)}°` : `AOS from ${needleAz.toFixed(0)}°`}>
      <circle r="44" class="ring" />
      {#each Array(36) as _, i (i)}
        <line y1="-44" y2={i % 9 === 0 ? -36 : -40} transform="rotate({i * 10})" class="tick" />
      {/each}
      <text y="-27" class="card">N</text><text x="30" y="3.5" class="card">E</text>
      <text y="33" class="card">S</text><text x="-30" y="3.5" class="card">W</text>
      <g class="needle" style="transform: rotate({needleRot}deg)" class:aos={!up}>
        <path d="M0,-40 L5,0 L0,6 L-5,0 Z" />
      </g>
      <circle r="3" class="hub" />
    </svg>
    <div class="elbar" title="Elevation">
      <div class="fill" style="height: {elFrac * 100}%"></div>
      <span class="mark" style="bottom: {(30 / 90) * 100}%">30</span>
      <span class="mark" style="bottom: {(60 / 90) * 100}%">60</span>
    </div>
  </div>

  {#if look}
    <div class="foot">
      {#if up}
        <span>RNG <b>{Math.round(look.range_km)}</b> km</span>
        <span>{look.range_rate_kms < 0 ? 'approaching' : 'receding'} <b>{Math.abs(look.range_rate_kms).toFixed(2)}</b> km/s</span>
        {#if pass}<span>LOS in <b>{clock((Date.parse(pass.los) - now.getTime()) / 1000)}</b> at {compass(pass.los_az)}</span>{/if}
      {:else if pass && aosIn > 0}
        <span data-testid="azel-aos">Point to <b>{pass.aos_az.toFixed(0)}°</b> {compass(pass.aos_az)} — rises in <b>{clock(aosIn)}</b>, max {pass.max_el.toFixed(0)}°</span>
      {:else}
        <span>Below the horizon</span>
      {/if}
    </div>
  {/if}
</div>

<style>
  .azel {
    border: 2px solid var(--lcd-border);
    border-radius: 8px;
    background: var(--lcd-bg);
    color: var(--lcd-fg);
    padding: 8px 12px 10px;
    margin-bottom: 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .azel.live {
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--ok) 60%, transparent);
  }
  .head {
    display: flex;
    gap: 8px;
    align-items: center;
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.06em;
  }
  .title {
    opacity: 0.8;
    margin-right: auto;
  }
  .badge {
    border: 1px solid currentColor;
    border-radius: 3px;
    padding: 0 5px;
  }
  .badge.predict {
    color: var(--accent);
  }
  .badge.live {
    color: var(--ok);
    animation: blink 1.6s steps(1) infinite;
  }
  @keyframes blink {
    50% {
      opacity: 0.4;
    }
  }
  .counters {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 14px;
  }
  .counter {
    display: grid;
    grid-template-columns: 1fr auto;
    grid-template-areas: 'lbl lbl' 'num deg' 'sub sub';
    align-items: baseline;
    column-gap: 2px;
    border-left: 2px solid var(--lcd-dim);
    padding-left: 8px;
  }
  .lbl {
    grid-area: lbl;
    font-size: 12px;
    font-weight: 700;
  }
  .num {
    grid-area: num;
    font-family: var(--font-seg);
    font-weight: 700;
    font-size: clamp(26px, 2.6vw, 36px);
    text-align: right;
    text-shadow: var(--lcd-glow);
    font-variant-numeric: tabular-nums;
  }
  .num.neg {
    opacity: 0.55;
  }
  .deg {
    grid-area: deg;
    font-size: 18px;
    font-weight: 700;
  }
  .sub {
    grid-area: sub;
    text-align: right;
    font-size: 12px;
    font-weight: 600;
    min-height: 16px;
  }
  .trend.up {
    color: var(--ok);
  }
  .gauges {
    display: flex;
    gap: 12px;
    align-items: stretch;
    justify-content: center;
  }
  .dial {
    width: 120px;
    height: 120px;
  }
  .ring {
    fill: none;
    stroke: var(--lcd-dim);
    stroke-width: 1.5;
  }
  .tick {
    stroke: var(--lcd-dim);
    stroke-width: 1;
  }
  .card {
    font: 700 8px var(--font-ui);
    fill: var(--lcd-fg);
    text-anchor: middle;
  }
  .needle {
    transition: transform 0.9s linear;
  }
  .needle path {
    fill: var(--lcd-fg);
  }
  .needle.aos path {
    fill: none;
    stroke: var(--lcd-fg);
    stroke-width: 1.2;
    stroke-dasharray: 2 1.5;
  }
  .hub {
    fill: var(--lcd-fg);
  }
  .elbar {
    position: relative;
    width: 22px;
    border: 1.5px solid var(--lcd-dim);
    border-radius: 4px;
    overflow: hidden;
  }
  .fill {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    background: var(--lcd-fg);
    transition: height 0.9s linear;
  }
  .mark {
    position: absolute;
    left: 0;
    right: 0;
    border-top: 1px dashed var(--lcd-dim);
    font-size: 8px;
    font-weight: 700;
    text-align: center;
    line-height: 1;
    mix-blend-mode: difference;
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    font-size: 12px;
    font-weight: 600;
    justify-content: center;
  }
  .foot b {
    font-family: var(--font-seg);
  }
</style>
