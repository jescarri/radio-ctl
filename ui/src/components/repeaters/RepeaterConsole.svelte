<script lang="ts">
  import { repeatersFromCSV } from '../../lib/csv';
  import { formatMHz } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import type { Repeater } from '../../lib/types';
  import Modal from '../common/Modal.svelte';
  import RepeaterForm from './RepeaterForm.svelte';

  let { radio }: { radio: Radio } = $props();

  let list = $state<Repeater[]>([]);
  let filter = $state('');
  let editing = $state<Repeater | null>(null);
  let confirmDelete = $state<number | null>(null);
  let message = $state('');
  let csvOpen = $state(false);
  let csvText = $state('');

  async function load() {
    list = (await radio.run('load repeaters', () => radio.api.repeaters())) ?? list;
  }
  $effect(() => {
    void radio.catalogVersion; // reload when anyone changes the catalog
    load();
  });

  const shown = $derived(
    list.filter((r) => {
      const q = filter.trim().toLowerCase();
      if (!q) return true;
      return [r.name, r.callsign, r.location, formatMHz(r.output_hz, 3)].some((v) => v?.toLowerCase().includes(q));
    }),
  );

  const input = (r: Repeater) => (r.shift === '+' ? r.output_hz + r.offset_hz : r.shift === '-' ? r.output_hz - r.offset_hz : r.output_hz);

  async function tune(r: Repeater, memory?: number) {
    const res = await radio.run(`tune ${r.name}`, () => radio.api.applyRepeater(r.id!, memory));
    if (res) {
      radio.state = res.state;
      message = `Radio set to ${r.name}: ${res.steps.join(', ')}`;
    }
  }
  async function remove(id: number) {
    confirmDelete = null;
    await radio.run('delete repeater', () => radio.api.deleteRepeater(id));
    load();
  }
  function saved(r: Repeater, doTune: boolean) {
    editing = null;
    message = `Saved ${r.name}`;
    load();
    if (doTune) tune(r);
  }

  const csvPreview = $derived(csvText.trim() ? repeatersFromCSV(csvText) : null);
  async function importCSV() {
    if (!csvPreview) return;
    let ok = 0;
    const errs = [...csvPreview.errors];
    for (const r of csvPreview.repeaters) {
      try {
        await radio.api.createRepeater(r);
        ok++;
      } catch (e) {
        errs.push(`${r.name}: ${(e as Error).message}`);
      }
    }
    message = `Imported ${ok} repeater(s)${errs.length ? `; ${errs.length} problem(s): ${errs.slice(0, 3).join('; ')}` : ''}`;
    csvOpen = false;
    csvText = '';
    load();
  }
  async function csvFile(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (f) csvText = await f.text();
  }
</script>

<div class="layout">
  <section class="card">
    <h2>Add a repeater</h2>
    <p class="muted small">Type the output frequency — shift and offset follow the band plan; pick the tone and save.</p>
    <RepeaterForm {radio} onsaved={saved} />
  </section>

  <section class="card">
    <div class="head">
      <h2>Repeaters <span class="muted">({list.length})</span></h2>
      <input type="search" placeholder="Search name, call, place, MHz" bind:value={filter} aria-label="Search repeaters" />
      <button class="btn" onclick={() => (csvOpen = true)}>Import CSV</button>
    </div>
    {#if message}<p class="msg" role="status">{message}</p>{/if}
    <div class="scroll">
      <table class="list" data-testid="repeater-list">
        <thead>
          <tr><th>Name</th><th>Output</th><th>Input</th><th>Tone</th><th>Where</th><th></th></tr>
        </thead>
        <tbody>
          {#each shown as r (r.id)}
            <tr>
              <td><strong>{r.name}</strong>{#if r.callsign}<br /><span class="muted small">{r.callsign}</span>{/if}</td>
              <td class="mono">{formatMHz(r.output_hz)}</td>
              <td class="mono">{formatMHz(input(r))} <span class="muted">{r.shift === 'none' ? '' : `${r.shift}${r.offset_hz / 1e6}`}</span></td>
              <td>{r.tone_mode === 'none' ? '—' : `${r.tone_mode === 'tsql' ? 'TSQL' : 'T'} ${r.tone_hz?.toFixed(1)}`}</td>
              <td class="small">{r.location ?? ''}{r.memory ? ` · M${r.memory}` : ''}</td>
              <td class="actions">
                <button class="btn primary" onclick={() => tune(r)} data-testid="tune-{r.name}">Tune</button>
                {#if r.memory}<button class="btn" onclick={() => tune(r, r.memory)} title="Tune and store in memory {r.memory}">Tune + M{r.memory}</button>{/if}
                <button class="btn" onclick={() => (editing = r)}>Edit</button>
                {#if confirmDelete === r.id}
                  <button class="btn danger" onclick={() => remove(r.id!)}>Delete?</button>
                {:else}
                  <button class="btn" onclick={() => (confirmDelete = r.id!)} aria-label="Delete {r.name}">✕</button>
                {/if}
              </td>
            </tr>
          {:else}
            <tr><td colspan="6" class="muted">No repeaters{filter ? ' match' : ' yet'}.</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  </section>
</div>

<Modal title="Edit {editing?.name ?? ''}" open={editing !== null} onclose={() => (editing = null)}>
  {#if editing}
    {#key editing.id}
      <RepeaterForm {radio} initial={editing} onsaved={saved} oncancel={() => (editing = null)} />
    {/key}
  {/if}
</Modal>

<Modal title="Import repeaters from CSV" open={csvOpen} onclose={() => (csvOpen = false)}>
  <p class="small muted">
    Header row with <code>name</code> and <code>output_mhz</code>; optional <code>shift</code> (+ - none),
    <code>offset_khz</code>, <code>tone_hz</code>, <code>tone_mode</code> (none tone tsql), <code>callsign</code>,
    <code>location</code>, <code>notes</code>. Missing shift/offset come from the band plan.
  </p>
  <input type="file" accept=".csv,text/csv" onchange={csvFile} />
  <textarea bind:value={csvText} rows="8" placeholder="name,output_mhz,tone_hz&#10;Club,147.120,100.0" style="width:100%;margin-top:8px"></textarea>
  {#if csvPreview}
    <p class="small">{csvPreview.repeaters.length} repeater(s) ready{csvPreview.errors.length ? `, ${csvPreview.errors.length} problem(s): ${csvPreview.errors.join('; ')}` : ''}</p>
  {/if}
  {#snippet footer()}
    <button class="btn" onclick={() => (csvOpen = false)}>Cancel</button>
    <button class="btn primary" disabled={!csvPreview?.repeaters.length} onclick={importCSV}>Import</button>
  {/snippet}
</Modal>

<style>
  .layout {
    display: grid;
    grid-template-columns: minmax(320px, 420px) 1fr;
    gap: 16px;
    align-items: start;
  }
  h2 {
    margin: 0 0 6px;
    font-size: 17px;
  }
  .small {
    font-size: 12px;
  }
  .head {
    display: flex;
    gap: 10px;
    align-items: center;
    flex-wrap: wrap;
    margin-bottom: 8px;
  }
  .head h2 {
    margin: 0;
    margin-right: auto;
  }
  .scroll {
    overflow-x: auto;
  }
  .actions {
    white-space: nowrap;
    text-align: right;
  }
  .actions .btn {
    padding: 4px 8px;
    margin-left: 4px;
  }
  .msg {
    color: var(--ok);
    margin: 4px 0 8px;
  }
  @media (max-width: 900px) {
    .layout {
      grid-template-columns: 1fr;
    }
  }
</style>
