<script lang="ts">
  import type { Radio } from '../../lib/radio.svelte';
  import { CTCSS_TONES } from '../../lib/tones';
  import type { Satellite, TrackingStatus, Transponder } from '../../lib/types';

  // The uplink CTCSS tone, impossible to miss: what it is, where it came
  // from (SatNOGS text or entered by hand), whether the radio has it right
  // now, and a warning when an FM satellite's tone is unknown — with a
  // selector to set it on the spot.
  interface Props {
    radio: Radio;
    sat: Satellite;
    tp: Transponder;
    live: TrackingStatus | null;
    onsaved: (s: Satellite) => void;
  }
  let { radio, sat, tp, live, onsaved }: Props = $props();

  const fm = $derived(tp.uplink_mode === 'FM');
  const tone = $derived(tp.tone_hz ?? 0);
  const upBand = $derived(tp.uplink_band ?? 'Sub');
  const kind = $derived(
    tone ? 'set' : tp.tone_source === 'satnogs' ? 'none' : fm ? 'unknown' : 'linear',
  );
  const source = $derived.by(() => {
    if (tp.tone_source === 'satnogs') return `SatNOGS DB: “${tp.notes || tp.name}”`;
    if (tp.tone_source === 'manual') return 'entered by hand';
    return '';
  });

  // What the radio's uplink receiver actually has (tracking only).
  const radioTone = $derived.by(() => {
    if (!live || live.simulate) return null;
    const d = radio.display(upBand);
    return { on: d.tone_on, hz: d.tone_hz ?? 0 };
  });
  const radioOk = $derived(
    radioTone && (tone ? radioTone.on && Math.abs(radioTone.hz - tone) < 0.05 : !radioTone.on),
  );

  let editing = $state(false);
  let choice = $state('');
  let busy = $state(false);
  let error = $state('');
  let note = $state('');

  function edit() {
    choice = tone ? String(tone) : '';
    error = '';
    editing = true;
  }

  async function save() {
    busy = true;
    error = '';
    try {
      const hz = choice ? Number(choice) : 0;
      const updated = await radio.api.updateTransponder(sat.id!, tp.id!, {
        ...tp, tone_hz: hz || undefined, tone_source: hz ? 'manual' : undefined,
      });
      editing = false;
      onsaved(updated);
      // A running session applies the tone only at start: restart it in place.
      if (live && live.transponder_id === tp.id) {
        await radio.api.startTracking({
          satellite_id: sat.id!, transponder_id: tp.id!, downlink_hz: live.downlink_sat_hz, stop_at_los: live.stop_at_los,
        });
        note = hz ? `Tone ${hz.toFixed(1)} Hz set on the radio.` : 'Tone switched off on the radio.';
      } else {
        note = hz ? `Tone ${hz.toFixed(1)} Hz saved — applied when you start tracking.` : 'Tone removed.';
      }
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<div class="tone {kind}" data-testid="tone-panel">
  <div class="main">
    <span class="label">UPLINK TONE</span>
    {#if kind === 'set'}
      <span class="value" data-testid="tone-value"><span class="unit">CTCSS</span> <span class="num">{tone.toFixed(1)}</span> <span class="unit">Hz</span></span>
    {:else if kind === 'none'}
      <span class="value small">No tone</span>
    {:else if kind === 'unknown'}
      <span class="value small">⚠ Unknown</span>
    {:else}
      <span class="value small">None — {tp.uplink_mode} transponder</span>
    {/if}
    <span class="spacer"></span>
    {#if !editing}
      <button class="btn" onclick={edit} data-testid="tone-edit">{tone ? 'Change' : 'Set tone'}</button>
    {/if}
  </div>

  <div class="detail" data-testid="tone-source">
    {#if kind === 'set'}
      Sent on the uplink ({upBand}) whenever you transmit — source: {source}.
    {:else if kind === 'none'}
      SatNOGS says no tone is needed — {source}.
    {:else if kind === 'unknown'}
      Neither SatNOGS nor your catalog records a tone for this FM satellite. Many need one (often 67.0 Hz); check its
      AMSAT or operator page before transmitting, then set it here.
    {:else}
      SSB/CW transponders don't use CTCSS.
    {/if}
  </div>

  {#if radioTone}
    <div class="radio" class:ok={radioOk} class:bad={!radioOk} data-testid="tone-radio">
      {#if radioOk}
        ✓ Radio {upBand}: {radioTone.on ? `TONE on, ${radioTone.hz.toFixed(1)} Hz` : 'tone off'}
      {:else}
        ⚠ Radio {upBand}: {radioTone.on ? `TONE on, ${radioTone.hz.toFixed(1)} Hz` : 'tone off'} — expected
        {tone ? `${tone.toFixed(1)} Hz` : 'no tone'}. Restart tracking or change it here.
      {/if}
    </div>
  {:else if live?.simulate}
    <div class="radio">Simulation (read-only daemon): the tone is not sent to the radio.</div>
  {/if}

  {#if editing}
    <form class="editor" onsubmit={(e) => { e.preventDefault(); save(); }}>
      <label class="field">CTCSS tone for {sat.name} · {tp.name}
        <select bind:value={choice} data-testid="tone-select">
          <option value="">none</option>
          {#each CTCSS_TONES as t (t)}<option value={String(t)}>{t.toFixed(1)} Hz</option>{/each}
        </select>
      </label>
      <button type="button" class="btn" onclick={() => (editing = false)}>Cancel</button>
      <button type="submit" class="btn primary" disabled={busy} data-testid="tone-save">Save</button>
    </form>
  {/if}
  {#if error}<p class="err" role="alert">{error}</p>{/if}
  {#if note}<p class="note" role="status">{note}</p>{/if}
</div>

<style>
  .tone {
    border: 2px solid var(--line);
    border-radius: 8px;
    padding: 10px 14px;
    margin-top: 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .tone.set {
    border-color: var(--accent);
  }
  .tone.unknown {
    border-color: var(--warn);
    background: color-mix(in srgb, var(--warn) 8%, transparent);
  }
  .main {
    display: flex;
    align-items: center;
    gap: 14px;
    flex-wrap: wrap;
  }
  .label {
    font-size: 12px;
    font-weight: 700;
    letter-spacing: 0.06em;
    color: var(--dim);
  }
  .value {
    font-weight: 700;
    color: var(--accent);
    display: flex;
    align-items: baseline;
    gap: 6px;
  }
  .num {
    font-family: var(--font-seg);
    font-size: 30px;
  }
  .unit {
    font-size: 16px;
  }
  .value.small {
    font-family: var(--font-ui);
    font-size: 18px;
    color: var(--fg);
  }
  .unknown .value {
    color: var(--warn);
  }
  .spacer {
    flex: 1;
  }
  .detail {
    font-size: 13px;
    color: var(--dim);
  }
  .unknown .detail {
    color: var(--warn);
  }
  .radio {
    font-size: 13px;
    font-weight: 600;
  }
  .radio.ok {
    color: var(--ok);
  }
  .radio.bad {
    color: var(--bad);
  }
  .editor {
    display: flex;
    gap: 8px;
    align-items: flex-end;
    flex-wrap: wrap;
  }
  .err {
    color: var(--bad);
    margin: 0;
  }
  .note {
    color: var(--ok);
    margin: 0;
  }
</style>
