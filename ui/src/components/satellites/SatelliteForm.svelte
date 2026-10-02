<script lang="ts">
  import { untrack } from 'svelte';
  import type { Radio } from '../../lib/radio.svelte';
  import { CTCSS_TONES } from '../../lib/tones';
  import type { Satellite, Transponder, TransponderType } from '../../lib/types';

  interface Props {
    radio: Radio;
    initial?: Satellite | null;
    onsaved: (s: Satellite) => void;
    oncancel: () => void;
  }
  let { radio, initial = null, onsaved, oncancel }: Props = $props();

  // Editable rows keep frequencies as MHz strings.
  interface Row {
    id?: number;
    name: string;
    type: TransponderType;
    upLow: string;
    upHigh: string;
    downLow: string;
    downHigh: string;
    upMode: string;
    downMode: string;
    tone: string;
    upBand: 'Main' | 'Sub';
    notes: string;
    toneSource?: 'satnogs' | 'manual';
    origTone: string;
    satnogs?: string;
  }
  const mhz = (hz?: number) => (hz ? String(hz / 1e6) : '');
  const hz = (m: string) => Math.round(Number(m) * 1e6) || 0;
  const toRow = (t: Transponder): Row => ({
    id: t.id, name: t.name, type: t.type, upLow: mhz(t.uplink_low_hz),
    upHigh: t.uplink_high_hz && t.uplink_high_hz !== t.uplink_low_hz ? mhz(t.uplink_high_hz) : '',
    downLow: mhz(t.downlink_low_hz),
    downHigh: t.downlink_high_hz && t.downlink_high_hz !== t.downlink_low_hz ? mhz(t.downlink_high_hz) : '',
    upMode: t.uplink_mode, downMode: t.downlink_mode, tone: t.tone_hz ? String(t.tone_hz) : '',
    upBand: t.uplink_band ?? 'Sub', notes: t.notes ?? '',
    toneSource: t.tone_source, origTone: t.tone_hz ? String(t.tone_hz) : '', satnogs: t.satnogs_uuid,
  });
  const blank = (): Row => ({
    name: 'FM', type: 'fm', upLow: '', upHigh: '', downLow: '', downHigh: '', upMode: 'FM', downMode: 'FM',
    tone: '', upBand: 'Sub', notes: '',
    origTone: '',
  });

  // Captured once on purpose: the form is remounted ({#key}) per record.
  const init = untrack(() => initial);
  let name = $state(init?.name ?? '');
  let norad = $state(init?.norad_id ? String(init.norad_id) : '');
  let status = $state(init?.status ?? 'active');
  let notes = $state(init?.notes ?? '');
  let rows = $state<Row[]>(init?.transponders.length ? init.transponders.map(toRow) : [blank()]);
  let error = $state('');
  let busy = $state(false);

  function setType(r: Row, t: TransponderType) {
    r.type = t;
    if (t === 'beacon') {
      r.upLow = r.upHigh = r.downHigh = r.tone = '';
      r.upMode = '';
      if (r.downMode === 'USB' || r.downMode === 'LSB' || !r.downMode) r.downMode = 'CW';
      if (r.name === 'FM' || r.name === 'Linear') r.name = 'Beacon';
      return;
    }
    if (!r.upMode) r.upMode = 'FM';
    if (t === 'fm' || t === 'simplex') {
      r.upMode = r.downMode = 'FM';
      r.upHigh = r.downHigh = '';
    } else {
      r.upMode = t === 'linear_inverting' ? 'LSB' : 'USB';
      r.downMode = 'USB';
      if (r.name === 'FM') r.name = 'Linear';
    }
  }

  async function save() {
    error = '';
    const sat: Satellite = {
      name: name.trim(),
      norad_id: Number(norad || 0),
      status: status as Satellite['status'],
      notes: notes.trim(),
      transponders: rows.map((r) => {
        const t: Transponder = {
          name: r.name.trim(), type: r.type, uplink_low_hz: hz(r.upLow), downlink_low_hz: hz(r.downLow),
          uplink_mode: r.upMode, downlink_mode: r.downMode, uplink_band: r.upBand, notes: r.notes.trim(),
        };
        if (r.id) t.id = r.id;
        if (r.type === 'linear' || r.type === 'linear_inverting') {
          t.uplink_high_hz = hz(r.upHigh);
          t.downlink_high_hz = hz(r.downHigh);
        }
        if (r.type === 'beacon') {
          t.uplink_low_hz = 0;
          t.uplink_mode = '';
        } else if (r.tone) {
          t.tone_hz = Number(r.tone);
          // A tone left as imported keeps its SatNOGS provenance.
          t.tone_source = r.toneSource === 'satnogs' && r.tone === r.origTone ? 'satnogs' : 'manual';
        } else if (r.toneSource === 'satnogs' && !r.origTone) t.tone_source = 'satnogs';
        if (r.satnogs) t.satnogs_uuid = r.satnogs;
        return t;
      }),
    };
    busy = true;
    try {
      onsaved(init?.id ? await radio.api.updateSatellite(init.id, sat) : await radio.api.createSatellite(sat));
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<form onsubmit={(e) => { e.preventDefault(); save(); }} class="form" data-testid="satellite-form">
  <div class="row">
    <label class="field grow">Name <input bind:value={name} required placeholder="e.g. PO-101" data-testid="sat-name" /></label>
    <label class="field">NORAD ID <input bind:value={norad} inputmode="numeric" size="7" /></label>
    <label class="field">Status
      <select bind:value={status}><option>active</option><option>inactive</option><option>unknown</option></select>
    </label>
  </div>
  <label class="field">Notes <input bind:value={notes} /></label>

  <h4>Transponders</h4>
  {#each rows as r, i (i)}
    <fieldset class="tp">
      <div class="row">
        <label class="field grow">Name <input bind:value={r.name} required data-testid="tp-name-{i}" /></label>
        <label class="field">Type
          <select value={r.type} onchange={(e) => setType(r, e.currentTarget.value as TransponderType)} data-testid="tp-type-{i}">
            <option value="fm">FM</option><option value="simplex">FM simplex, same band (APRS digipeater)</option><option value="linear">linear</option><option value="linear_inverting">linear, inverting</option>
            <option value="beacon">beacon / telemetry (receive only)</option>
          </select>
        </label>
        {#if r.type === 'beacon' || r.type === 'simplex'}
          <label class="field">Receive on
            <select value={r.upBand === 'Main' ? 'Sub' : 'Main'} onchange={(e) => (r.upBand = e.currentTarget.value === 'Main' ? 'Sub' : 'Main')}
              title="The IC-910 receiver that listens to this channel">
              <option>Main</option><option>Sub</option>
            </select>
          </label>
        {:else}
          <label class="field">TX on
            <select bind:value={r.upBand} title="The IC-910 receiver that transmits in satellite mode">
              <option>Sub</option><option>Main</option>
            </select>
          </label>
        {/if}
        {#if rows.length > 1}
          <button type="button" class="btn danger" onclick={() => rows.splice(i, 1)} aria-label="Remove transponder">✕</button>
        {/if}
      </div>
      {#if r.type !== 'beacon'}
      <div class="row">
        <label class="field">Uplink {r.type === 'fm' || r.type === 'simplex' ? '' : 'low '}(MHz) <input bind:value={r.upLow} required size="10" data-testid="tp-up-{i}" /></label>
        {#if r.type === 'linear' || r.type === 'linear_inverting'}<label class="field">Uplink high <input bind:value={r.upHigh} required size="10" /></label>{/if}
        <label class="field">Mode
          <select bind:value={r.upMode}><option>FM</option><option>USB</option><option>LSB</option><option>CW</option></select>
        </label>
        <label class="field">Tone
          <select bind:value={r.tone}>
            <option value="">none</option>
            {#each CTCSS_TONES as t (t)}<option value={String(t)}>{t.toFixed(1)}</option>{/each}
          </select>
        </label>
      </div>
      {/if}
      <div class="row">
        <label class="field">Downlink {r.type === 'fm' || r.type === 'beacon' || r.type === 'simplex' ? '' : 'low '}(MHz) <input bind:value={r.downLow} required size="10" data-testid="tp-down-{i}" /></label>
        {#if r.type === 'linear' || r.type === 'linear_inverting'}<label class="field">Downlink high <input bind:value={r.downHigh} required size="10" /></label>{/if}
        <label class="field">Mode
          <select bind:value={r.downMode}><option>FM</option><option>USB</option><option>LSB</option><option>CW</option></select>
        </label>
      </div>
    </fieldset>
  {/each}
  <button type="button" class="btn" onclick={() => rows.push({ ...blank(), name: `Transponder ${rows.length + 1}` })}>+ Transponder</button>

  {#if error}<p class="err" role="alert">{error}</p>{/if}
  <div class="actions">
    <button type="button" class="btn" onclick={oncancel}>Cancel</button>
    <button type="submit" class="btn primary" disabled={busy} data-testid="sat-save">Save</button>
  </div>
</form>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .row {
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
    align-items: flex-end;
  }
  .grow {
    flex: 1;
    min-width: 140px;
  }
  h4 {
    margin: 6px 0 0;
  }
  .tp {
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 10px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
  }
  .err {
    color: var(--bad);
    margin: 0;
  }
  .actions {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
  }
</style>
