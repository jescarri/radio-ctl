<script lang="ts">
  import { compass, polar } from '../../lib/geo';
  import type { Look, Pass } from '../../lib/types';

  // Polar sky plot: the horizon is the outer ring, the zenith the centre,
  // north up. Shows the pass path (AOS green, LOS red) and the satellite now.
  interface Props {
    points?: Look[];
    pass?: Pass | null;
    look?: Look | null;
  }
  let { points = [], pass = null, look = null }: Props = $props();

  const R = 100;
  const path = $derived(
    points
      .filter((p) => p.el >= 0)
      .map((p, i) => {
        const [x, y] = polar(p.az, p.el, R);
        return `${i ? 'L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`;
      })
      .join(''),
  );
  const aos = $derived(pass ? polar(pass.aos_az, 0, R) : null);
  const los = $derived(pass ? polar(pass.los_az, 0, R) : null);
  const tca = $derived(pass ? polar(pass.tca_az, pass.max_el, R) : null);
  const now = $derived(look && look.el > 0 ? polar(look.az, look.el, R) : null);
</script>

<svg
  class="sky"
  viewBox="-118 -118 236 236"
  role="img"
  aria-label={look ? `Sky plot: azimuth ${look.az.toFixed(0)}°, elevation ${look.el.toFixed(0)}°` : 'Sky plot'}
  data-testid="sky-plot"
>
  <circle r={R} class="ring horizon" />
  <circle r={(R * 2) / 3} class="ring" />
  <circle r={R / 3} class="ring" />
  <path d="M0,-{R}V{R}M-{R},0H{R}" class="ring" />
  <text y={-R - 6} class="card">N</text>
  <text x={R + 8} y="3" class="card">E</text>
  <text y={R + 12} class="card">S</text>
  <text x={-R - 8} y="3" class="card">W</text>
  <text x="3" y={-(R * 2) / 3 + 9} class="deg">30°</text>
  <text x="3" y={-R / 3 + 9} class="deg">60°</text>

  {#if path}<path d={path} class="path" />{/if}
  {#if aos}<circle cx={aos[0]} cy={aos[1]} r="4" class="aos"><title>AOS {compass(pass!.aos_az)}</title></circle>{/if}
  {#if los}<circle cx={los[0]} cy={los[1]} r="4" class="los"><title>LOS {compass(pass!.los_az)}</title></circle>{/if}
  {#if tca}<text x={tca[0] + 6} y={tca[1] - 4} class="deg">{pass!.max_el.toFixed(0)}°</text>{/if}
  {#if now}
    <circle cx={now[0]} cy={now[1]} r="9" class="halo" />
    <circle cx={now[0]} cy={now[1]} r="5" class="now" data-testid="sky-now" />
  {/if}
</svg>

<style>
  .sky {
    width: 100%;
    max-width: 320px;
    display: block;
    margin: 0 auto;
  }
  .ring {
    fill: none;
    stroke: var(--line);
    stroke-width: 1;
  }
  .horizon {
    fill: var(--map-sea);
    stroke: var(--dim);
  }
  .card {
    font: 700 11px var(--font-ui);
    fill: var(--dim);
    text-anchor: middle;
  }
  .deg {
    font: 9px var(--font-ui);
    fill: var(--dim);
  }
  .path {
    fill: none;
    stroke: var(--map-sel);
    stroke-width: 2.5;
    stroke-linecap: round;
  }
  .aos {
    fill: var(--ok);
  }
  .los {
    fill: var(--bad);
  }
  .now {
    fill: var(--map-sel);
    stroke: var(--surface);
    stroke-width: 1.5;
  }
  .halo {
    fill: none;
    stroke: var(--map-sel);
    stroke-width: 1.5;
    opacity: 0.5;
  }
</style>
