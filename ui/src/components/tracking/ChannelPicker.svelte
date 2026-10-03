<script lang="ts">
  import { formatMHz } from '../../lib/freq';
  import { channelKind, isBeacon, isLinear } from '../../lib/transponder';
  import type { Satellite, Transponder } from '../../lib/types';

  // Every channel of the satellite as a card — linear (SSB) and FM
  // transponders first, then beacons and telemetry to listen to. One click
  // (or the number key shown on the card, or the arrow keys) switches; while
  // tracking, the radio follows at once.
  interface Props {
    sat: Satellite;
    selected: number | null;
    /** transponder the tracker is running on */
    liveId?: number | null;
    busy?: boolean;
    onpick: (tp: Transponder) => void;
  }
  let { sat, selected, liveId = null, busy = false, onpick }: Props = $props();

  const mhz = (lo: number, hi?: number) => (hi && hi !== lo ? `${formatMHz(lo, 3)}–${formatMHz(hi, 3)}` : formatMHz(lo, 3));
  let cards = $state<HTMLButtonElement[]>([]);

  // Keys on a focused card pick channels and stop here, so they don't also
  // reach the front panel (arrows tune, digits enter a frequency there).
  function key(e: KeyboardEvent, i: number) {
    if (e.ctrlKey || e.altKey || e.metaKey) return;
    const n = sat.transponders.length;
    let j = -1;
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') j = (i + 1) % n;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') j = (i - 1 + n) % n;
    if (/^[1-9]$/.test(e.key) && Number(e.key) <= n) j = Number(e.key) - 1;
    if (j < 0) return;
    e.preventDefault();
    e.stopPropagation();
    cards[j]?.focus();
    onpick(sat.transponders[j]);
  }
</script>

<div class="channels" role="radiogroup" aria-label="{sat.name} channels" data-testid="channels">
  {#each sat.transponders as tp, i (tp.id)}
    {@const k = channelKind(tp)}
    {@const on = tp.id === selected}
    <button
      bind:this={cards[i]}
      class="card {k.cls}"
      class:on
      role="radio"
      aria-checked={on}
      tabindex={on || (selected === null && i === 0) ? 0 : -1}
      disabled={busy && !on}
      onclick={() => onpick(tp)}
      onkeydown={(e) => key(e, i)}
      data-testid="channel-{i + 1}"
      title="{k.label}{i < 9 ? ` — key ${i + 1} with the cards focused` : ''}"
    >
      <span class="top">
        {#if i < 9}<kbd>{i + 1}</kbd>{/if}
        <span class="chip">{k.chip}{tp.type === 'linear_inverting' ? ' ⇅' : ''}</span>
        <span class="name">{tp.name}</span>
        {#if tp.id === liveId}<span class="live">● LIVE</span>{/if}
      </span>
      <span class="what">{k.label}</span>
      <span class="freqs mono">
        <span>↓ {mhz(tp.downlink_low_hz, tp.downlink_high_hz)} {tp.downlink_mode}</span>
        {#if !isBeacon(tp)}
          <span>↑ {mhz(tp.uplink_low_hz, tp.uplink_high_hz)} {tp.uplink_mode}</span>
        {/if}
      </span>
      <span class="tags">
        {#if k.transmit}<span class="tag tx">TX + RX</span>{:else}<span class="tag">RX only</span>{/if}
        {#if tp.tone_hz}<span class="tag">T {tp.tone_hz.toFixed(1)}</span>
        {:else if tp.type === 'fm' && tp.tone_source !== 'satnogs'}<span class="tag warn">tone ?</span>{/if}
        {#if isLinear(tp)}<span class="tag">passband</span>{/if}
      </span>
    </button>
  {/each}
</div>

<style>
  .channels {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 2px 2px 6px;
  }
  @media (max-width: 700px) {
    .channels {
      flex-wrap: nowrap;
      overflow-x: auto;
      scroll-snap-type: x proximity;
    }
  }
  .card {
    flex: 0 0 auto;
    min-width: 230px;
    max-width: 300px;
    text-align: left;
    display: flex;
    flex-direction: column;
    gap: 3px;
    padding: 8px 10px;
    border-radius: 8px;
    border: 1px solid var(--line);
    border-left: 4px solid var(--kind);
    background: var(--surface);
    cursor: pointer;
    scroll-snap-align: start;
    --kind: var(--dim);
  }
  .card.linear {
    --kind: var(--accent);
  }
  .card.fm {
    --kind: var(--ok);
  }
  .card.beacon {
    --kind: var(--warn);
  }
  .card.data {
    --kind: #a77bdb;
  }
  .card:hover:not(:disabled) {
    background: var(--surface-2);
  }
  .card.on {
    border-color: var(--kind);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--kind) 45%, transparent);
    background: var(--surface-2);
  }
  .card:disabled {
    opacity: 0.5;
    cursor: progress;
  }
  .top {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  kbd {
    font: 600 10px var(--font-ui);
    border: 1px solid var(--line);
    border-radius: 3px;
    padding: 0 4px;
    color: var(--dim);
  }
  .chip {
    white-space: nowrap;
    font-size: 11px;
    font-weight: 800;
    color: var(--kind);
    letter-spacing: 0.04em;
  }
  .name {
    min-width: 0;
    font-weight: 600;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .live {
    white-space: nowrap;
    margin-left: auto;
    color: var(--ok);
    font-size: 11px;
    font-weight: 700;
  }
  .what {
    font-size: 12px;
    color: var(--dim);
  }
  .freqs {
    display: flex;
    flex-direction: column;
    font-size: 12px;
  }
  .tags {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
  }
  .tag {
    font-size: 10px;
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 0 6px;
    color: var(--dim);
  }
  .tag.tx {
    color: var(--fg);
  }
  .tag.warn {
    color: var(--warn);
    border-color: var(--warn);
  }
</style>
