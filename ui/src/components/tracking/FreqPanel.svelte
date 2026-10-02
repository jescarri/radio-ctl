<script lang="ts">
  import { formatFreq, formatMHz } from '../../lib/freq';
  import { clock, compass, shift } from '../../lib/geo';
  import { dopplerDown, dopplerUp, downlinkRange, isBeacon, isLinear, isSimplex, isSingle, tune } from '../../lib/transponder';
  import type { Look, Pass, Transponder, TrackingStatus } from '../../lib/types';
  import Dial from '../radio/Dial.svelte';

  // The radio side of tracking, drawn like the IC-910's display: downlink and
  // uplink as the radio is (or would be) set — Doppler corrected — with the
  // satellite-frame frequencies and shifts, the look angles and the pass
  // clock, and the passband tuner. While the tracker runs every value comes
  // from it; otherwise it is a live preview for the selected transponder.
  interface Props {
    tp: Transponder | null;
    look: Look | null;
    /** Look at the next AOS: below the horizon the radio is parked on its Doppler. */
    aosLook?: Look | null;
    pass: Pass | null;
    now: Date;
    /** Tracker status when it is tracking this transponder. */
    live: TrackingStatus | null;
    /** Passband position (satellite frame) used while not tracking. */
    position: number;
    onposition: (hz: number) => void;
    /** SYNC: back to the middle of the passband / nominal FM (tracker re-sends both). */
    onsync?: () => void;
    syncing?: boolean;
  }
  let { tp, look, aosLook = null, pass, now, live, position, onposition, onsync, syncing = false }: Props = $props();

  const downBand = $derived(tp?.uplink_band === 'Main' ? 'Sub' : 'Main');
  // A simplex channel transmits on the receiver that hears it.
  const upBand = $derived(tp && isSimplex(tp) ? downBand : (tp?.uplink_band ?? 'Sub'));
  const parked = $derived(!!look && look.el <= 0 && !!aosLook);
  const rr = $derived(parked ? aosLook!.range_rate_kms : (look?.range_rate_kms ?? 0));

  const preview = $derived.by(() => {
    if (!tp) return null;
    const { uplink, downlink } = tune(tp, position);
    const down = isSingle(tp) ? position || tp.downlink_low_hz : downlink;
    return {
      downSat: down,
      upSat: uplink,
      down: Math.round(dopplerDown(down, rr)),
      up: uplink ? Math.round(dopplerUp(uplink, rr)) : 0,
    };
  });
  const v = $derived(
    live && live.downlink_hz
      ? { downSat: live.downlink_sat_hz!, upSat: live.uplink_sat_hz ?? 0, down: live.downlink_hz, up: live.uplink_hz ?? 0 }
      : preview,
  );

  const range = $derived(tp ? downlinkRange(tp) : [0, 0]);
  // While the operator turns the dial here, steps build on the last target
  // rather than on the tracker's (up to a second old) report.
  let target = $state<{ hz: number; at: number } | null>(null);
  const satPos = $derived(target && now.getTime() - target.at < 1500 ? target.hz : (v?.downSat ?? 0));
  const steps = [10, 50, 100, 500];
  let step = $state(10);

  const passClock = $derived.by(() => {
    if (!pass) return '';
    const t = now.getTime();
    const aos = Date.parse(pass.aos);
    const los = Date.parse(pass.los);
    if (t < aos) return `AOS in ${clock((aos - t) / 1000)}`;
    if (t < los) return `LOS in ${clock((los - t) / 1000)}`;
    return 'pass over';
  });

  function move(hz: number) {
    target = { hz, at: Date.now() };
    onposition(hz);
  }
  function nudge(d: number) {
    if (!tp) return;
    if (isLinear(tp)) move(Math.min(range[1], Math.max(range[0], satPos + d)));
    else move(Math.min(tp.downlink_low_hz + 20_000, Math.max(tp.downlink_low_hz - 20_000, satPos + d)));
  }
  function sync() {
    if (!tp) return;
    target = null;
    if (onsync && live) onsync();
    else onposition(isSingle(tp) ? tp.downlink_low_hz : tune(tp).downlink);
  }
</script>

<div class="lcd" data-testid="freq-panel">
  {#if tp && v}
    <div class="row">
      <div class="tags">
        <span class="role">DOWNLINK</span>
        <span class="tag">{downBand.toUpperCase()}</span>
        <span class="tag seg14">{tp.downlink_mode}</span>
        <span class="tag">RX</span>
      </div>
      <div class="freq" data-testid="downlink-freq" aria-label="Downlink {formatMHz(v.down, 5)} MHz">{formatFreq(v.down)}</div>
      <div class="meta">
        <span class="shift">Doppler {shift(v.down - v.downSat)}</span>
        <span class="dim">sat {formatMHz(v.downSat, 5)}</span>
      </div>
    </div>
    {#if isBeacon(tp)}
      <div class="row rxonly" data-testid="rx-only">
        <div class="tags"><span class="role">UPLINK</span><span class="tag">RX ONLY</span></div>
        <div class="noup">— receive only: nothing is transmitted on this channel —</div>
      </div>
    {:else}
    <div class="row">
      <div class="tags">
        <span class="role">UPLINK</span>
        <span class="tag">{upBand.toUpperCase()}</span>
        <span class="tag seg14">{tp.uplink_mode}</span>
        <span class="tag">TX</span>
        {#if tp.tone_hz}<span class="tag tonetag" data-testid="tone-tag">TONE {tp.tone_hz.toFixed(1)}</span>
        {:else if tp.uplink_mode === 'FM' && tp.tone_source !== 'satnogs'}<span class="tag tonetag unknown">TONE ?</span>{/if}
        {#if tp.type === 'linear_inverting'}<span class="tag">INV</span>{/if}
        {#if isSimplex(tp)}<span class="tag" title="Half duplex on one receiver: the uplink is the duplex offset">DUP</span>{/if}
      </div>
      <div class="freq" data-testid="uplink-freq" aria-label="Uplink {formatMHz(v.up, 5)} MHz">{formatFreq(v.up)}</div>
      <div class="meta">
        <span class="shift">Doppler {shift(v.up - v.upSat)}</span>
        <span class="dim">sat {formatMHz(v.upSat, 5)}</span>
      </div>
    </div>
    {/if}
  {:else}
    <div class="empty">Select a satellite with a transponder</div>
  {/if}

  <div class="strip">
    {#if look}
      <span>AZ <b>{look.az.toFixed(1)}°</b> {compass(look.az)}</span>
      <span>EL <b class:up={look.el > 0}>{look.el.toFixed(1)}°</b></span>
      <span>RNG <b>{Math.round(look.range_km)}</b> km</span>
      <span>RR <b>{look.range_rate_kms > 0 ? '+' : ''}{look.range_rate_kms.toFixed(2)}</b> km/s</span>
      <span>ALT <b>{Math.round(look.alt_km)}</b> km</span>
    {/if}
    {#if passClock}<span class="clock" data-testid="pass-clock">{parked ? 'AOS Doppler · ' : ''}{passClock}</span>{/if}
  </div>
</div>

{#if tp}
  <div class="tuner">
    {#if isLinear(tp)}
      <div class="dialrow">
        <div class="dialbox" data-testid="track-dial">
          <Dial label="TUNE · {step} Hz" size={112} ontune={(dir) => nudge(dir * step)} />
          <div class="steps" role="radiogroup" aria-label="Dial step">
            {#each steps as s (s)}
              <button class="btn step" class:on={step === s} role="radio" aria-checked={step === s} onclick={() => (step = s)}>{s}</button>
            {/each}
          </div>
        </div>
        <div class="slidebox">
          <input
            type="range"
            min={range[0]}
            max={range[1]}
            step="10"
            value={satPos}
            oninput={(e) => move(Number(e.currentTarget.value))}
            aria-label="Position in the {tp.name} passband"
            data-testid="track-passband"
          />
          <div class="scale muted small"><span>{formatMHz(range[0], 3)}</span><span>passband (satellite frame) · sat {formatMHz(satPos, 5)}</span><span>{formatMHz(range[1], 3)}</span></div>
          {@render buttons()}
          <p class="muted small">Turn the dial here or either dial on the radio (RX or TX): the other side follows.</p>
        </div>
      </div>
    {:else}
      <p class="muted small">{isBeacon(tp) ? 'Beacon' : isSimplex(tp) ? 'Simplex (one receiver, uplink through the duplex offset)' : 'FM'}: fine-tune the downlink for satellite drift (±20 kHz).</p>
      {@render buttons()}
    {/if}
  </div>
{/if}

{#snippet buttons()}
  <div class="nudge">
    {#each [-1000, -100, -10, 10, 100, 1000] as d (d)}
      <button class="btn" onclick={() => nudge(d)}>{d > 0 ? '+' : '−'}{Math.abs(d) >= 1000 ? `${Math.abs(d) / 1000} kHz` : `${Math.abs(d)} Hz`}</button>
    {/each}
    <button class="btn primary sync" onclick={sync} disabled={syncing} data-testid="track-sync"
      title={tp && isLinear(tp) ? 'Back to the middle of the passband and re-send both frequencies' : 'Back to the nominal frequency and re-send both frequencies'}>
      ⟲ Sync{tp && isLinear(tp) ? ' to centre' : ''}
    </button>
  </div>
{/snippet}

<style>
  .lcd {
    background: var(--lcd-bg);
    color: var(--lcd-fg);
    border: 2px solid var(--lcd-border);
    border-radius: 8px;
    padding: 10px 14px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    box-shadow: inset 0 0 18px rgba(0, 0, 0, 0.45);
  }
  .row {
    display: grid;
    grid-template-columns: 1fr auto;
    grid-template-areas: 'tags meta' 'freq meta';
    column-gap: 12px;
    align-items: end;
  }
  .tags {
    grid-area: tags;
    display: flex;
    gap: 6px;
    align-items: center;
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.05em;
  }
  .role {
    opacity: 0.8;
    min-width: 72px;
  }
  .tag {
    border: 1px solid currentColor;
    border-radius: 3px;
    padding: 0 4px;
  }
  .seg14 {
    font-family: var(--font-seg14);
  }
  .tonetag {
    font-size: 13px;
    padding: 0 6px;
    background: var(--lcd-fg);
    color: var(--surface);
  }
  .tonetag.unknown {
    background: none;
    color: inherit;
  }
  .freq {
    grid-area: freq;
    font-family: var(--font-seg);
    font-weight: 700;
    font-size: clamp(30px, 4.6vw, 50px);
    line-height: 1.05;
    text-shadow: var(--lcd-glow);
    white-space: nowrap;
  }
  .meta {
    grid-area: meta;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    font-size: 12px;
    font-weight: 600;
    white-space: nowrap;
  }
  .dim {
    color: var(--lcd-dim);
  }
  .strip {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 16px;
    border-top: 1px solid var(--lcd-dim);
    padding-top: 6px;
    font-size: 12px;
    font-weight: 600;
  }
  .strip b {
    font-family: var(--font-seg);
    font-weight: 700;
  }
  .strip b.up {
    text-decoration: underline;
  }
  .clock {
    margin-left: auto;
  }
  .noup {
    grid-area: freq;
    color: var(--lcd-dim);
    font-weight: 600;
    padding: 6px 0;
  }
  .empty {
    padding: 24px 0;
    text-align: center;
    color: var(--lcd-dim);
    font-weight: 600;
  }
  .tuner {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 8px;
  }
  .tuner input[type='range'] {
    width: 100%;
  }
  .scale {
    display: flex;
    justify-content: space-between;
  }
  .nudge {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .sync {
    margin-left: auto;
  }
  .dialrow {
    display: flex;
    gap: 16px;
    align-items: center;
  }
  .dialbox {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
  }
  .slidebox {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .steps {
    display: flex;
    gap: 2px;
  }
  .step {
    font-size: 11px;
    padding: 1px 6px;
  }
  .step.on {
    border-color: var(--accent);
    color: var(--accent);
  }
  @media (max-width: 600px) {
    .dialrow {
      flex-direction: column;
      align-items: stretch;
    }
  }
  .small {
    font-size: 12px;
    margin: 0;
  }
</style>
