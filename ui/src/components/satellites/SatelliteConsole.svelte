<script lang="ts">
  import { formatMHz } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import { isLinear } from '../../lib/transponder';
  import type { Satellite, Transponder } from '../../lib/types';
  import Modal from '../common/Modal.svelte';
  import PassbandTuner from './PassbandTuner.svelte';
  import SatelliteForm from './SatelliteForm.svelte';

  let { radio }: { radio: Radio } = $props();

  let sats = $state<Satellite[]>([]);
  let selectedId = $state<number | null>(null);
  let filter = $state('');
  let editing = $state<Satellite | null | 'new'>(null);
  let confirmDelete = $state(false);
  let active = $state<{ sat: number; tp: number } | null>(null);
  let message = $state('');

  async function load() {
    const list = await radio.run('load satellites', () => radio.api.satellites());
    if (!list) return;
    sats = list;
    if (selectedId === null || !list.some((s) => s.id === selectedId)) selectedId = list[0]?.id ?? null;
  }
  $effect(() => {
    void radio.catalogVersion;
    load();
  });

  const shown = $derived(sats.filter((s) => s.name.toLowerCase().includes(filter.trim().toLowerCase())));
  const sel = $derived(sats.find((s) => s.id === selectedId) ?? null);

  const rangeText = (low: number, high?: number) =>
    high && high !== low ? `${formatMHz(low, 3)}–${formatMHz(high, 3)}` : formatMHz(low, 4);

  async function setUp(sat: Satellite, tp: Transponder) {
    const res = await radio.run(`set up ${sat.name}`, () => radio.api.applyTransponder(sat.id!, tp.id!));
    if (res) {
      radio.state = res.state;
      active = { sat: sat.id!, tp: tp.id! };
      message = `${sat.name} ${tp.name}: ${res.steps.join(', ')}`;
    }
  }
  async function remove() {
    if (!sel) return;
    confirmDelete = false;
    await radio.run('delete satellite', () => radio.api.deleteSatellite(sel.id!));
    load();
  }
  function saved(s: Satellite) {
    editing = null;
    selectedId = s.id ?? null;
    message = `Saved ${s.name}`;
    load();
  }
</script>

<div class="layout">
  <aside class="card">
    <div class="head">
      <h2>Satellites</h2>
      <button class="btn primary" onclick={() => (editing = 'new')} data-testid="add-satellite">+ Add</button>
    </div>
    <input type="search" placeholder="Filter" bind:value={filter} aria-label="Filter satellites" />
    <ul class="sats" data-testid="satellite-list">
      {#each shown as s (s.id)}
        <li>
          <button class:sel={s.id === selectedId} onclick={() => (selectedId = s.id!)}>
            <strong>{s.name}</strong>
            <span class="muted small">{s.transponders.length} transponder{s.transponders.length === 1 ? '' : 's'}{s.status !== 'active' ? ` · ${s.status}` : ''}</span>
          </button>
        </li>
      {:else}
        <li class="muted">No satellites.</li>
      {/each}
    </ul>
  </aside>

  <section class="card detail">
    {#if sel}
      <div class="head">
        <h2>{sel.name}</h2>
        {#if sel.norad_id}<span class="muted">NORAD {sel.norad_id}</span>{/if}
        <span class="status {sel.status}">{sel.status}</span>
        <span class="spacer"></span>
        <button class="btn" onclick={() => (editing = sel)}>Edit</button>
        {#if confirmDelete}
          <button class="btn danger" onclick={remove}>Delete {sel.name}?</button>
          <button class="btn" onclick={() => (confirmDelete = false)}>Keep</button>
        {:else}
          <button class="btn" onclick={() => (confirmDelete = true)}>Delete</button>
        {/if}
      </div>
      {#if sel.notes}<p class="muted">{sel.notes}</p>{/if}
      {#if message}<p class="msg" role="status">{message}</p>{/if}

      {#each sel.transponders as tp (tp.id)}
        <div class="tp" class:active={active?.sat === sel.id && active?.tp === tp.id}>
          <div class="tphead">
            <strong>{tp.name}</strong>
            <span class="badge">{tp.type === 'fm' ? 'FM' : tp.type === 'linear' ? 'linear' : 'linear · inverting'}</span>
            <span class="spacer"></span>
            <button class="btn primary" onclick={() => setUp(sel, tp)} data-testid="setup-{tp.name}">Set up radio</button>
          </div>
          <table class="list">
            <tbody>
              <tr><td class="muted">Uplink (TX, {tp.uplink_band ?? 'Sub'})</td><td class="mono">{rangeText(tp.uplink_low_hz, tp.uplink_high_hz)} MHz</td><td>{tp.uplink_mode}</td><td>{tp.tone_hz ? `tone ${tp.tone_hz.toFixed(1)} Hz` : ''}</td></tr>
              <tr><td class="muted">Downlink (RX, {tp.uplink_band === 'Main' ? 'Sub' : 'Main'})</td><td class="mono">{rangeText(tp.downlink_low_hz, tp.downlink_high_hz)} MHz</td><td>{tp.downlink_mode}</td><td></td></tr>
            </tbody>
          </table>
          {#if isLinear(tp) && active?.sat === sel.id && active?.tp === tp.id}
            <PassbandTuner {radio} sat={sel} {tp} />
          {/if}
        </div>
      {:else}
        <p class="muted">No transponders — edit the satellite to add one.</p>
      {/each}
      <p class="muted small">
        "Set up radio" turns on satellite mode and programs both receivers. For Doppler tracking during a pass,
        point Gpredict at this daemon's rigctld (port 4532, Duplex TRX, VFO Up = Sub, VFO Down = Main).
      </p>
    {:else}
      <p class="muted">Select or add a satellite.</p>
    {/if}
  </section>
</div>

<Modal title={editing === 'new' ? 'Add satellite' : `Edit ${editing?.name ?? ''}`} open={editing !== null} onclose={() => (editing = null)}>
  {#if editing !== null}
    {#key editing === 'new' ? 'new' : editing.id}
      <SatelliteForm {radio} initial={editing === 'new' ? null : editing} onsaved={saved} oncancel={() => (editing = null)} />
    {/key}
  {/if}
</Modal>

<style>
  .layout {
    display: grid;
    grid-template-columns: 280px 1fr;
    gap: 16px;
    align-items: start;
  }
  .head {
    display: flex;
    gap: 10px;
    align-items: center;
    flex-wrap: wrap;
    margin-bottom: 8px;
  }
  h2 {
    margin: 0;
    font-size: 17px;
    margin-right: auto;
  }
  .detail h2 {
    margin-right: 0;
  }
  .spacer {
    flex: 1;
  }
  aside input {
    width: 100%;
  }
  .sats {
    list-style: none;
    padding: 0;
    margin: 8px 0 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .sats button {
    width: 100%;
    text-align: left;
    background: none;
    border: 1px solid transparent;
    border-radius: 6px;
    padding: 6px 8px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
  }
  .sats button:hover {
    background: var(--surface-2);
  }
  .sats button.sel {
    border-color: var(--accent);
    background: var(--surface-2);
  }
  .small {
    font-size: 12px;
  }
  .status {
    font-size: 12px;
    border-radius: 10px;
    padding: 1px 8px;
    border: 1px solid var(--line);
  }
  .status.active {
    color: var(--ok);
    border-color: var(--ok);
  }
  .tp {
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 10px 12px;
    margin-bottom: 10px;
  }
  .tp.active {
    border-color: var(--accent);
  }
  .tphead {
    display: flex;
    gap: 10px;
    align-items: center;
    margin-bottom: 6px;
  }
  .badge {
    font-size: 11px;
    color: var(--dim);
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 0 8px;
  }
  .msg {
    color: var(--ok);
  }
  @media (max-width: 800px) {
    .layout {
      grid-template-columns: 1fr;
    }
  }
</style>
