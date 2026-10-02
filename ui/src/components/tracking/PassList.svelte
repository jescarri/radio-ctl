<script lang="ts">
  import { clock, compass } from '../../lib/geo';
  import type { PassEntry } from '../../lib/types';

  // Upcoming passes of my satellites, soonest first: a countdown to AOS and
  // the AOS date and time in the browser's time zone.
  interface Props {
    passes: PassEntry[];
    now: Date;
    selected?: number | null;
    onselect: (p: PassEntry) => void;
    /** Replay this pass on the map and sky plot. */
    onpredict?: (p: PassEntry) => void;
  }
  let { passes, now, selected = null, onselect, onpredict }: Props = $props();

  // No timeZone option: Intl uses the browser's zone.
  const fmt = new Intl.DateTimeFormat(undefined, {
    weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit',
  });
  const zone = new Intl.DateTimeFormat(undefined, { timeZoneName: 'short' })
    .formatToParts(new Date()).find((x) => x.type === 'timeZoneName')?.value ?? '';
  const zoneName = Intl.DateTimeFormat().resolvedOptions().timeZone;

  /** Countdown to AOS ("in 12:34", "in 1d 2:03:04"), or the time left in view. */
  function until(p: PassEntry): string {
    const t = now.getTime();
    const aos = Date.parse(p.aos);
    const los = Date.parse(p.los);
    if (t >= aos && t < los) return `in view · LOS ${clock((los - t) / 1000)}`;
    const s = Math.max(0, (aos - t) / 1000);
    const days = Math.floor(s / 86400);
    return `in ${days ? `${days}d ` : ''}${clock(s - days * 86400)}`;
  }
</script>

<table class="list passes" data-testid="pass-list">
  <thead>
    <tr><th>Satellite</th><th>AOS in</th><th title={zoneName}>AOS time{zone ? ` (${zone})` : ''}</th><th>Max el</th><th>Direction</th><th>Duration</th>{#if onpredict}<th></th>{/if}</tr>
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
        <td class="mono" data-testid="pass-countdown">{until(p)}</td>
        <td class="mono" data-testid="pass-aos" title="{new Date(p.aos).toString()}">{fmt.format(new Date(p.aos))}</td>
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
      <tr><td colspan={onpredict ? 7 : 6} class="muted">No passes above the minimum elevation in this window.</td></tr>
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
