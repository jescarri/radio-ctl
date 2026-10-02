<script lang="ts">
  import { formatMHz } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import { channelKind, isBeacon, isLinear } from '../../lib/transponder';
  import { selection } from '../../lib/selection.svelte';
  import type { Satellite, TLE, Transponder } from '../../lib/types';
  import Modal from '../common/Modal.svelte';
  import SyncTLEButton from '../common/SyncTLEButton.svelte';
  import CatalogBrowser from './CatalogBrowser.svelte';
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
  let view = $state<'mine' | 'catalog'>('mine');
  let tle = $state<TLE | null>(null);
  let pasting = $state(false);
  let tleText = $state('');
  let tleError = $state('');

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

  const shown = $derived(
    sats
      .filter((s) => s.name.toLowerCase().includes(filter.trim().toLowerCase()))
      .sort((a, b) => Number(!!b.favorite) - Number(!!a.favorite)),
  );
  const sel = $derived(sats.find((s) => s.id === selectedId) ?? null);

  // Orbital elements of the selected satellite.
  $effect(() => {
    const n = sel?.norad_id;
    void radio.orbitVersion;
    tle = null;
    if (n) radio.api.tle(n).then((t) => (tle = t), () => (tle = null));
  });
  const tleAge = $derived(tle ? (Date.now() - Date.parse(tle.epoch)) / 86_400_000 : 0);

  async function toggleFavorite(s: Satellite) {
    const r = await radio.run('favourite', () => radio.api.setFavorite(s.id!, !s.favorite));
    if (r) s.favorite = r.favorite;
  }
  function track(s: Satellite, tp: Transponder) {
    selection.set(s.norad_id!, s.id!, tp.id!);
    location.hash = '#tracking';
  }
  async function saveTLE() {
    tleError = '';
    try {
      tle = await radio.api.putTLE(tleText);
      pasting = false;
      tleText = '';
      message = `Orbital elements stored (epoch ${tle.epoch.slice(0, 16).replace('T', ' ')} UTC)`;
    } catch (e) {
      tleError = (e as Error).message;
    }
  }
  function added(id: number) {
    view = 'mine';
    selectedId = id;
    load();
  }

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

<div class="views" role="tablist" aria-label="Satellite views">
  <button role="tab" class:on={view === 'mine'} aria-selected={view === 'mine'} onclick={() => (view = 'mine')} data-testid="view-mine">My satellites</button>
  <button role="tab" class:on={view === 'catalog'} aria-selected={view === 'catalog'} onclick={() => (view = 'catalog')} data-testid="view-catalog">SatNOGS catalog</button>
</div>

{#if view === 'catalog'}
  <section class="card"><CatalogBrowser {radio} onadded={added} /></section>
{:else}
<div class="layout">
  <aside class="card">
    <div class="head">
      <h2>Satellites</h2>
      <button class="btn primary" onclick={() => (editing = 'new')} data-testid="add-satellite">+ Add</button>
    </div>
    <input type="search" placeholder="Filter" bind:value={filter} aria-label="Filter satellites" />
    <ul class="sats" data-testid="satellite-list">
      {#each shown as s (s.id)}
        <li class="satrow">
          <button class="star" class:fav={s.favorite} onclick={() => toggleFavorite(s)}
            aria-label="{s.favorite ? 'Unmark' : 'Mark'} {s.name} as favourite" aria-pressed={!!s.favorite}>{s.favorite ? '★' : '☆'}</button>
          <button class="pick" class:sel={s.id === selectedId} onclick={() => (selectedId = s.id!)}>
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
        {#if sel.source === 'satnogs'}<span class="status" title="Kept up to date by SatNOGS catalog syncs">SatNOGS</span>
        {:else if sel.source === 'edited'}<span class="status" title="From SatNOGS, edited by hand: syncs leave it alone">SatNOGS · edited</span>{/if}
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
      <p class="small tle" data-testid="tle-status">
        {#if !sel.norad_id}
          <span class="muted">No NORAD number — add one (Edit) to predict passes and track.</span>
        {:else if tle}
          Orbital elements: epoch {tle.epoch.slice(0, 10)} ({tleAge < 1 ? 'today' : `${Math.round(tleAge)} days old`}{tleAge > 14 ? ' — stale' : ''}), {tle.source}
        {:else}
          <span class="bad">No orbital elements</span> — sync the catalog or paste a TLE.
        {/if}
        {#if sel.norad_id}<button class="btn small" onclick={() => (pasting = true)}>Paste TLE</button> <SyncTLEButton {radio} />{/if}
      </p>
      {#if message}<p class="msg" role="status">{message}</p>{/if}

      {#each sel.transponders as tp (tp.id)}
        <div class="tp" class:active={active?.sat === sel.id && active?.tp === tp.id}>
          <div class="tphead">
            <strong>{tp.name}</strong>
            <span class="badge">{channelKind(tp).label}</span>
            <span class="spacer"></span>
            <button class="btn" onclick={() => setUp(sel, tp)} data-testid="setup-{tp.name}">{isBeacon(tp) ? 'Listen' : 'Set up radio'}</button>
            {#if sel.norad_id}
              <button class="btn primary" onclick={() => track(sel, tp)} data-testid="track-{tp.name}"
                title="Open the tracking page with Doppler correction for this transponder">Track ›</button>
            {/if}
          </div>
          <table class="list">
            <tbody>
              {#if isBeacon(tp)}<tr><td class="muted">Uplink</td><td colspan="3" class="muted">none — receive only</td></tr>{:else}<tr><td class="muted">Uplink (TX, {tp.uplink_band ?? 'Sub'})</td><td class="mono">{rangeText(tp.uplink_low_hz, tp.uplink_high_hz)} MHz</td><td>{tp.uplink_mode}</td><td data-testid="tone-{tp.name}">{#if tp.tone_hz}tone {tp.tone_hz.toFixed(1)} Hz <span class="muted small">({tp.tone_source === 'satnogs' ? 'from SatNOGS' : 'set by hand'})</span>{:else if tp.tone_source === 'satnogs'}<span class="muted small">no tone (SatNOGS)</span>{:else if tp.uplink_mode === 'FM'}<span class="bad small">tone unknown</span>{/if}</td></tr>{/if}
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
        "Set up radio" turns on satellite mode and programs both receivers at the nominal frequencies. "Track" follows
        the pass with Doppler correction. Gpredict works too: point it at this daemon's rigctld (port 4532, Duplex TRX,
        VFO Up = Sub, VFO Down = Main) — but don't run both trackers at once.
      </p>
    {:else}
      <p class="muted">Select or add a satellite.</p>
    {/if}
  </section>
</div>

{/if}

<Modal title="Paste orbital elements" open={pasting} onclose={() => (pasting = false)}>
  {#if pasting}
    <form class="tleform" onsubmit={(e) => { e.preventDefault(); saveTLE(); }}>
      <p class="muted small">Two-line element set, optionally preceded by the name line (e.g. from CelesTrak or Space-Track).</p>
      <textarea bind:value={tleText} rows="4" cols="72" spellcheck="false" class="mono" aria-label="TLE" data-testid="tle-text"></textarea>
      {#if tleError}<p class="bad" role="alert">{tleError}</p>{/if}
      <div class="actions">
        <button type="button" class="btn" onclick={() => (pasting = false)}>Cancel</button>
        <button type="submit" class="btn primary">Store</button>
      </div>
    </form>
  {/if}
</Modal>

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
  .satrow {
    display: flex;
    align-items: stretch;
    gap: 2px;
  }
  .star {
    background: none;
    border: 0;
    cursor: pointer;
    color: var(--dim);
    font-size: 16px;
    padding: 0 4px;
  }
  .star.fav {
    color: var(--warn);
  }
  .views {
    display: flex;
    gap: 4px;
    margin-bottom: 12px;
  }
  .views button {
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 6px 14px;
    cursor: pointer;
    font-weight: 600;
    color: var(--dim);
  }
  .views button.on {
    color: var(--fg);
    border-color: var(--accent);
  }
  .tle {
    display: flex;
    gap: 10px;
    align-items: center;
    flex-wrap: wrap;
  }
  .bad {
    color: var(--bad);
  }
  button.small {
    padding: 2px 8px;
    font-size: 12px;
  }
  .tleform {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .tleform textarea {
    font-size: 12px;
    width: 100%;
  }
  .actions {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
  }
  .sats .pick {
    flex: 1;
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
  .sats .pick:hover {
    background: var(--surface-2);
  }
  .sats .pick.sel {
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
