<script lang="ts">
  import { formatMHz } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import { downlinkRange, tune } from '../../lib/transponder';
  import type { Satellite, Transponder } from '../../lib/types';

  // Move within a linear passband: the downlink follows the slider and the
  // uplink follows the transponder (inverted on inverting transponders). Only
  // the two frequencies are sent, throttled, so dragging stays smooth.
  interface Props {
    radio: Radio;
    sat: Satellite;
    tp: Transponder;
  }
  let { radio, sat, tp }: Props = $props();

  const [low, high] = $derived(downlinkRange(tp));
  let down = $state(0);
  $effect(() => {
    down = tune(tp).downlink; // centre whenever the transponder changes
  });
  const up = $derived(tune(tp, down).uplink);

  let pending: ReturnType<typeof setTimeout> | undefined;
  let inflight = false;
  function send() {
    clearTimeout(pending);
    pending = setTimeout(async () => {
      if (inflight) return send();
      inflight = true;
      await radio.run('passband tune', () => radio.api.tuneTransponder(sat.id!, tp.id!, down));
      inflight = false;
    }, 120);
  }
  function move(hz: number) {
    down = Math.min(high, Math.max(low, hz));
    send();
  }
</script>

<div class="tuner" data-testid="passband-{tp.name}">
  <div class="freqs">
    <div><span class="muted small">downlink (RX) {tp.downlink_mode}</span><div class="f mono">{formatMHz(down, 5)}</div></div>
    <div><span class="muted small">uplink (TX) {tp.uplink_mode}{tp.type === 'linear_inverting' ? ' · inverting' : ''}</span><div class="f mono">{formatMHz(up, 5)}</div></div>
  </div>
  <input
    type="range"
    min={low}
    max={high}
    step="10"
    value={down}
    oninput={(e) => move(Number(e.currentTarget.value))}
    aria-label="Position in the {tp.name} passband"
  />
  <div class="scale muted small"><span>{formatMHz(low, 3)}</span><span>passband</span><span>{formatMHz(high, 3)}</span></div>
  <div class="nudge">
    {#each [-1000, -100, 100, 1000] as d (d)}
      <button class="btn" onclick={() => move(down + d)}>{d > 0 ? '+' : '−'}{Math.abs(d) >= 1000 ? `${Math.abs(d) / 1000} kHz` : `${Math.abs(d)} Hz`}</button>
    {/each}
  </div>
</div>

<style>
  .tuner {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 0;
  }
  .freqs {
    display: flex;
    gap: 24px;
  }
  .f {
    font-size: 20px;
    font-weight: 600;
  }
  .small {
    font-size: 12px;
  }
  input[type='range'] {
    width: 100%;
  }
  .scale {
    display: flex;
    justify-content: space-between;
  }
  .nudge {
    display: flex;
    gap: 6px;
  }
  .nudge .btn {
    padding: 3px 8px;
  }
</style>
