<script lang="ts">
  import { onMount } from 'svelte';
  import { formatMHz, inBand } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import { theme, type ThemeChoice } from '../../lib/theme.svelte';
  import type { ImportResult, Simplex } from '../../lib/types';

  let { radio }: { radio: Radio } = $props();

  // --- theme (also saved in the daemon so it follows you between devices) ---
  function choose(t: ThemeChoice) {
    theme.set(t);
    radio.api.putSettings({ theme: t === 'system' ? null : t }).catch(() => {});
  }
  onMount(async () => {
    const s = await radio.api.settings().catch(() => null);
    const t = s?.theme;
    if ((t === 'dark' || t === 'light') && theme.choice === 'system') theme.set(t);
  });

  // --- simplex channels ---
  let channels = $state<Simplex[]>([]);
  let chName = $state('');
  let chMHz = $state('');
  let chMode = $state('FM');
  let chErr = $state('');
  async function loadChannels() {
    channels = (await radio.run('load channels', () => radio.api.simplex())) ?? channels;
  }
  $effect(() => {
    void radio.catalogVersion;
    loadChannels();
  });
  async function addChannel(e: Event) {
    e.preventDefault();
    chErr = '';
    const hz = Math.round(Number(chMHz) * 1e6);
    if (!inBand(hz)) {
      chErr = 'Frequency must be in the 2 m, 70 cm or 23 cm band';
      return;
    }
    try {
      await radio.api.createSimplex({ name: chName.trim() || formatMHz(hz, 3), freq_hz: hz, mode: chMode });
      chName = chMHz = '';
      loadChannels();
    } catch (err) {
      chErr = (err as Error).message;
    }
  }

  // --- export / import ---
  let importText = $state('');
  let importMode = $state<'merge' | 'replace'>('merge');
  let confirmReplace = $state(false);
  let result = $state<ImportResult | null>(null);
  let ioErr = $state('');

  async function download() {
    ioErr = '';
    try {
      const yaml = await radio.api.exportYAML();
      const url = URL.createObjectURL(new Blob([yaml], { type: 'application/yaml' }));
      const a = document.createElement('a');
      a.href = url;
      a.download = `radio-ctl-${new Date().toISOString().slice(0, 10)}.yaml`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      ioErr = (e as Error).message;
    }
  }
  async function pick(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (f) importText = await f.text();
  }
  async function runImport() {
    ioErr = '';
    result = null;
    if (importMode === 'replace' && !confirmReplace) {
      confirmReplace = true;
      return;
    }
    confirmReplace = false;
    try {
      result = await radio.api.importYAML(importText, importMode);
      importText = '';
    } catch (e) {
      ioErr = (e as Error).message;
    }
  }
</script>

<div class="grid">
  <section class="card">
    <h2>Appearance</h2>
    <div class="choices" role="radiogroup" aria-label="Theme">
      {#each [['system', 'Follow system'], ['dark', 'Dark'], ['light', 'Light (radio LCD)']] as [v, l] (v)}
        <label><input type="radio" name="theme" checked={theme.choice === v} onchange={() => choose(v as ThemeChoice)} /> {l}</label>
      {/each}
    </div>
  </section>

  <section class="card">
    <h2>Daemon</h2>
    {#if radio.info}
      <table class="list">
        <tbody>
          <tr><td class="muted">Radio</td><td>{radio.info.model}</td></tr>
          <tr><td class="muted">Link</td><td class="mono">{radio.info.device} @ {radio.info.baud}</td></tr>
          <tr><td class="muted">Version</td><td>{radio.info.version}</td></tr>
          <tr><td class="muted">Mode</td><td>{radio.info.read_only ? 'read-only (nothing is written to the radio)' : 'control'}</td></tr>
          <tr><td class="muted">Transmit</td><td>{radio.info.transmit_enabled ? 'enabled' : 'disabled (PTT, CW and VOX refused)'}</td></tr>
        </tbody>
      </table>
    {:else}
      <p class="muted">Not connected.</p>
    {/if}
  </section>

  <section class="card">
    <h2>Simplex channels</h2>
    <form class="inline" onsubmit={addChannel}>
      <input bind:value={chName} placeholder="name" aria-label="Channel name" />
      <input bind:value={chMHz} placeholder="MHz" size="9" aria-label="Frequency in MHz" required />
      <select bind:value={chMode} aria-label="Mode"><option>FM</option><option>USB</option><option>LSB</option><option>CW</option></select>
      <button class="btn">Add</button>
    </form>
    {#if chErr}<p class="err">{chErr}</p>{/if}
    <table class="list">
      <tbody>
        {#each channels as c (c.id)}
          <tr>
            <td>{c.name}</td><td class="mono">{formatMHz(c.freq_hz)}</td><td>{c.mode}</td>
            <td class="actions">
              <button class="btn primary" onclick={() => radio.run(`tune ${c.name}`, () => radio.api.applySimplex(c.id!))}>Tune</button>
              <button class="btn" aria-label="Delete {c.name}" onclick={async () => { await radio.run('delete', () => radio.api.deleteSimplex(c.id!)); loadChannels(); }}>✕</button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>

  <section class="card">
    <h2>Backup &amp; restore</h2>
    <p class="muted small">Satellites, repeaters, simplex channels and settings as YAML.</p>
    <button class="btn" onclick={download} data-testid="export">Download YAML</button>
    <div class="imp">
      <input type="file" accept=".yaml,.yml,.json" onchange={pick} aria-label="YAML file to import" />
      <textarea bind:value={importText} rows="6" placeholder="…or paste YAML here" aria-label="YAML to import"></textarea>
      <div class="inline">
        <label><input type="radio" bind:group={importMode} value="merge" /> merge (update by name)</label>
        <label><input type="radio" bind:group={importMode} value="replace" /> replace everything</label>
        <button class="btn primary" disabled={!importText.trim()} onclick={runImport}>
          {confirmReplace ? 'Really replace all satellites, repeaters and channels?' : 'Import'}
        </button>
      </div>
    </div>
    {#if result}
      <p class="ok" role="status">
        Imported: satellites +{result.satellites.created}/~{result.satellites.updated}, repeaters +{result.repeaters.created}/~{result.repeaters.updated},
        channels +{result.simplex.created}/~{result.simplex.updated}.
      </p>
    {/if}
    {#if ioErr}<p class="err" role="alert">{ioErr}</p>{/if}
  </section>
</div>

<style>
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(360px, 1fr));
    gap: 16px;
    align-items: start;
  }
  h2 {
    margin: 0 0 10px;
    font-size: 17px;
  }
  .choices {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .inline {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
    margin-bottom: 8px;
  }
  .imp {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 10px;
  }
  .actions {
    text-align: right;
    white-space: nowrap;
  }
  .actions .btn {
    padding: 3px 8px;
  }
  .small {
    font-size: 12px;
  }
  .err {
    color: var(--bad);
  }
  .ok {
    color: var(--ok);
  }
</style>
