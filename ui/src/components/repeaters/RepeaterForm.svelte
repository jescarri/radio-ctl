<script lang="ts">
  import { untrack } from 'svelte';
  import { formatMHz, inBand } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import { CTCSS_TONES } from '../../lib/tones';
  import type { Repeater } from '../../lib/types';

  // Quick entry: type the output frequency and the shift/offset fill in from
  // the band plan (unless you have typed them yourself); pick a tone; save.
  interface Props {
    radio: Radio;
    initial?: Repeater | null;
    onsaved: (r: Repeater, tune: boolean) => void;
    oncancel?: () => void;
  }
  let { radio, initial = null, onsaved, oncancel }: Props = $props();

  // Captured once on purpose: the form is remounted ({#key}) per record.
  const init = untrack(() => initial);
  let outMHz = $state(init ? formatMHz(init.output_hz, 4) : '');
  let name = $state(init?.name ?? '');
  let callsign = $state(init?.callsign ?? '');
  let shift = $state<string>(init?.shift ?? '');
  let offsetKHz = $state(init ? String(init.offset_hz / 1000) : '');
  let toneMode = $state(init?.tone_mode ?? 'tone');
  let toneHz = $state(init?.tone_hz ?? 88.5);
  let band = $state(init?.band ?? '');
  let narrow = $state(init?.narrow ?? false);
  let memory = $state(init?.memory ? String(init.memory) : '');
  let location = $state(init?.location ?? '');
  let notes = $state(init?.notes ?? '');
  let manualShift = !!init;
  let error = $state('');
  let busy = $state(false);

  const outHz = $derived(Math.round(Number(outMHz) * 1e6));
  const validOut = $derived(outMHz !== '' && inBand(outHz));
  const inputHz = $derived(
    shift === '+' ? outHz + Number(offsetKHz) * 1000 : shift === '-' ? outHz - Number(offsetKHz) * 1000 : outHz,
  );

  let suggestTimer: ReturnType<typeof setTimeout> | undefined;
  $effect(() => {
    const hz = outHz;
    if (!validOut || manualShift) return;
    clearTimeout(suggestTimer);
    suggestTimer = setTimeout(async () => {
      const s = await radio.api.suggestRepeater(hz).catch(() => null);
      if (s && !manualShift) {
        shift = s.shift;
        offsetKHz = String(s.offset_hz / 1000);
      }
    }, 250);
  });

  async function save(tune: boolean) {
    error = '';
    if (!validOut) {
      error = 'Output frequency must be in the 2 m, 70 cm or 23 cm band (MHz, e.g. 146.940)';
      return;
    }
    const r: Repeater = {
      name: name.trim() || `${formatMHz(outHz, 3)}${callsign ? ' ' + callsign : ''}`,
      callsign: callsign.trim(),
      output_hz: outHz,
      shift: (shift || 'none') as Repeater['shift'],
      offset_hz: Math.round(Number(offsetKHz || 0) * 1000),
      tone_mode: toneMode as Repeater['tone_mode'],
      band: band as Repeater['band'],
      narrow,
      memory: Number(memory || 0),
      location: location.trim(),
      notes: notes.trim(),
    };
    if (toneMode !== 'none') r.tone_hz = toneHz;
    busy = true;
    try {
      const saved = init?.id ? await radio.api.updateRepeater(init.id, r) : await radio.api.createRepeater(r);
      onsaved(saved, tune);
      if (!init) {
        outMHz = name = callsign = location = notes = memory = '';
        shift = offsetKHz = '';
        manualShift = false;
      }
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<form class="form" onsubmit={(e) => { e.preventDefault(); save(false); }} data-testid="repeater-form">
  <div class="row">
    <label class="field grow">Output (MHz)
      <input bind:value={outMHz} inputmode="decimal" placeholder="146.940" required data-testid="rpt-output" />
    </label>
    <label class="field">Shift
      <select bind:value={shift} onchange={() => (manualShift = true)} data-testid="rpt-shift">
        <option value="">auto</option><option value="-">−</option><option value="+">+</option><option value="none">simplex</option>
      </select>
    </label>
    <label class="field">Offset (kHz)
      <input bind:value={offsetKHz} oninput={() => (manualShift = true)} inputmode="decimal" size="7" data-testid="rpt-offset" />
    </label>
  </div>
  {#if validOut}
    <p class="muted hint">Listen on {formatMHz(outHz)} MHz, transmit on {formatMHz(inputHz)} MHz</p>
  {/if}
  <div class="row">
    <fieldset class="tone">
      <legend>Tone</legend>
      {#each [['none', 'off'], ['tone', 'tone'], ['tsql', 'tone squelch']] as [v, l] (v)}
        <label><input type="radio" bind:group={toneMode} value={v} /> {l}</label>
      {/each}
    </fieldset>
    <label class="field">CTCSS
      <select bind:value={toneHz} disabled={toneMode === 'none'} data-testid="rpt-tone">
        {#each CTCSS_TONES as t (t)}<option value={t}>{t.toFixed(1)}</option>{/each}
      </select>
    </label>
  </div>
  <div class="row">
    <label class="field grow">Name <input bind:value={name} placeholder="auto: frequency + call" data-testid="rpt-name" /></label>
    <label class="field">Callsign <input bind:value={callsign} size="8" /></label>
  </div>
  <div class="row">
    <label class="field grow">Location <input bind:value={location} /></label>
    <label class="field">Receiver
      <select bind:value={band}><option value="">Main</option><option value="Sub">Sub</option></select>
    </label>
    <label class="field">Memory <input bind:value={memory} type="number" min="0" max="99" style="width:70px" /></label>
    <label class="check"><input type="checkbox" bind:checked={narrow} /> narrow</label>
  </div>
  <label class="field">Notes <input bind:value={notes} /></label>
  {#if error}<p class="err" role="alert">{error}</p>{/if}
  <div class="actions">
    {#if oncancel}<button type="button" class="btn" onclick={oncancel}>Cancel</button>{/if}
    <button type="submit" class="btn" disabled={busy}>Save</button>
    <button type="button" class="btn primary" disabled={busy} onclick={() => save(true)} data-testid="rpt-save-tune">Save &amp; tune</button>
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
  .tone {
    border: 1px solid var(--line);
    border-radius: 6px;
    display: flex;
    gap: 12px;
    padding: 4px 10px 6px;
    margin: 0;
  }
  .tone legend {
    font-size: 12px;
    color: var(--dim);
  }
  .check {
    display: flex;
    gap: 4px;
    align-items: center;
    padding-bottom: 8px;
  }
  .hint {
    margin: -4px 0 0;
    font-size: 12px;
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
