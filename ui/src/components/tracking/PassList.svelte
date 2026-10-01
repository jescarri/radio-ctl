<script lang="ts">
  import { clock, compass } from '../../lib/geo';
  import type { PassEntry } from '../../lib/types';

  // Upcoming passes of my satellites, soonest first, with a countdown.
  interface Props {
    passes: PassEntry[];
    now: Date;
    selected?: number | null;
    onselect: (p: PassEntry) => void;
    /** Replay this pass on the map and sky plot. */
    onpredict?: (p: PassEntry) => void;
  }
  let { passes, now, selected = null, onselect, onpredict }: Props = $props();

  const fmt = new Intl.DateTimeFormat(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' });

  function when(p: PassEntry): string {
    const t = now.getTime();
    const aos = Date.parse(p.aos);
    const los = Date.parse(p.los);
    if (t >= aos && t < los) return `in view · LOS ${clock((los - t) / 1000)}`;
    if (aos - t < 3 * 3600_000) return `in ${clock((aos - t) / 1000)}`;
    return fmt.format(new Date(aos));
  }
</script>

<table class="list passes" data-testid="pass-list">
  <thead>
    <tr><th>Satellite</th><th>AOS</th><th>Max el</th><th>Direction</th><th>Duration</th>{#if onpredict}<th></th>{/if}</tr>
  </thead>
  <tbody>
    {#each passes as p (p.norad_id + p.aos)}
      {@const live = now.getTime() >= Date.parse(p.aos) && now.getTime() < Date.parse(p.los)}
      <tr class:live class:sel={p.norad_id === selected} onclick={() => onselect(p)}>
        <td>
          <button class="link" onclick={(e) => { e.stopPropagation(); onselect(p); }}>
            {#if p.favorite}<span class="star" aria-label="favourite">★</span>{/if}{p.satellite}
          </button>
        </td>
        <td class="mono">{when(p)}</td>
        <td class="mono" class:high={p.max_el >= 45}>{p.max_el.toFixed(0)}°</td>
        <td>{compass(p.aos_az)} → {compass(p.los_az)}</td>
        <td class="mono">{clock(p.duration_s)}</td>
        {#if onpredict}
          <td class="act">
            <button class="btn small" onclick={(e) => { e.stopPropagation(); onpredict(p); }}
              title="Play this pass on the map and sky plot" data-testid="predict-pass">▶ Predict</button>
          </td>
        {/if}
      </tr>
    {:else}
      <tr><td colspan={onpredict ? 6 : 5} class="muted">No passes above the minimum elevation in this window.</td></tr>
    {/each}
  </tbody>
</table>

<style>
  .passes tr {
    cursor: pointer;
  }
  .passes tr:hover td {
    background: var(--surface-2);
  }
  .passes tr.sel td {
    box-shadow: inset 0 -1px 0 var(--accent);
  }
  .passes tr.live td {
    color: var(--ok);
    font-weight: 600;
  }
  .high {
    font-weight: 700;
  }
  .star {
    color: var(--warn);
    margin-right: 4px;
  }
  .act {
    text-align: right;
    width: 1%;
    white-space: nowrap;
  }
  .act .btn {
    font-size: 12px;
    padding: 2px 8px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    cursor: pointer;
    font-weight: 600;
  }
</style>
