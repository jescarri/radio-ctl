<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { formatMHz } from '../../lib/freq';
  import type { Radio } from '../../lib/radio.svelte';
  import SyncTLEButton from '../common/SyncTLEButton.svelte';
  import type { CatalogEntry, CatalogFilter, CatalogStatus, CatalogTransmitter } from '../../lib/types';

  // The SatNOGS DB mirror: every amateur satellite with its transmitters,
  // filterable, with a one-click IC-910 filter (uplink and downlink both on
  // 2 m / 70 cm / 23 cm, on different bands) and "add to my satellites".
  interface Props {
    radio: Radio;
    onadded: (id: number) => void;
  }
  let { radio, onadded }: Props = $props();

  let f = $state<CatalogFilter>({ ic910: true, alive: true, status: 'in orbit', q: '' });
  let entries = $state<CatalogEntry[]>([]);
  let total = $state(0);
  let status = $state<CatalogStatus | null>(null);
  let open = $state<number | null>(null);
  let busy = $state<number | null>(null);
  let syncing = $state(false);
  let message = $state('');
  let error = $state('');
  const PAGE = 100;

  async function load(more = false) {
    try {
      const r = await radio.api.catalog({ ...f, limit: PAGE, offset: more ? entries.length : 0 });
      entries = more ? [...entries, ...r.satellites] : r.satellites;
      total = r.total;
    } catch (e) {
      error = (e as Error).message;
    }
  }
  async function loadStatus() {
    try {
      status = await radio.api.catalogStatus();
    } catch {
      /* ignore */
    }
  }
  onMount(loadStatus);

  let debounce: ReturnType<typeof setTimeout> | undefined;
  $effect(() => {
    // Any filter change reloads (text search debounced).
    void [f.q, f.ic910, f.rx, f.alive, f.status, f.type, f.mode, f.band, f.has_tle, f.mine];
    clearTimeout(debounce);
    debounce = setTimeout(() => untrack(() => load()), 200);
  });
  $effect(() => {
    void radio.catalogVersion;
    untrack(() => {
      load();
      loadStatus();
    });
  });

  async function sync() {
    syncing = true;
    error = '';
    message = '';
    try {
      const r = await radio.api.syncCatalog('all');
      status = r.status;
      message = `Synced ${r.status.satellites} satellites, ${r.status.transmitters} transmitters and ${r.status.tles} orbital element sets.`;
    } catch (e) {
      error = (e as Error).message;
      loadStatus();
    } finally {
      syncing = false;
      load();
    }
  }

  async function add(e: CatalogEntry, replace = false) {
    busy = e.norad_id;
    error = '';
    message = '';
    try {
      const r = await radio.api.addFromCatalog(e.norad_id, replace);
      const n = r.satellite.transponders.length;
      const rx = r.satellite.transponders.filter((t) => t.type === 'beacon').length;
      message = `${r.created ? 'Added' : 'Updated'} ${r.satellite.name}: ${n - rx} transponder${n - rx === 1 ? '' : 's'}, ${rx} beacon/telemetry channel${rx === 1 ? '' : 's'}` +
        (r.tle === 'fetched' ? ', orbital elements fetched' : r.tle.startsWith('unavailable') ? ` — ${r.tle}` : '') + '.';
      await load();
      if (r.created) onadded(r.satellite.id!);
    } catch (err) {
      error = (err as Error).message;
    } finally {
      busy = null;
    }
  }

  const ago = (iso?: string) => {
    if (!iso) return 'never';
    const s = (Date.now() - Date.parse(iso)) / 1000;
    if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min ago`;
    if (s < 86400 * 2) return `${Math.round(s / 3600)} h ago`;
    return `${Math.round(s / 86400)} days ago`;
  };
  const mhz = (lo?: number, hi?: number) => (lo ? (hi && hi !== lo ? `${formatMHz(lo, 3)}–${formatMHz(hi, 3)}` : formatMHz(lo, 3)) : '');
  function linkText(t: CatalogTransmitter): string {
    const down = mhz(t.downlink_low, t.downlink_high);
    const up = mhz(t.uplink_low, t.uplink_high);
    return up ? `↑${up} ↓${down}` : `↓${down}`;
  }
  const shownTx = (e: CatalogEntry) => e.transmitters.filter((t) => t.match);
</script>

<div class="catalog">
  <div class="syncline">
    {#if status}
      <span class="muted small" data-testid="catalog-status">
        SatNOGS: {status.satellites} satellites, {status.transmitters} transmitters · synced {ago(status.catalog.synced_at)}
        {#if status.catalog.message && !status.catalog.ok} <span class="bad">({status.catalog.message})</span>{/if}
        · orbital elements: {status.tles}, {ago(status.tle.synced_at)}
        {#if status.offline} · <strong>offline</strong> (daemon started with --sat-sync=false){/if}
      </span>
    {/if}
    <span class="spacer"></span>
    <SyncTLEButton {radio} />
    <button class="btn" onclick={sync} disabled={syncing || status?.offline} data-testid="catalog-sync"
      title="Refresh the SatNOGS catalog and the orbital elements">
      {syncing ? 'Syncing…' : '⟳ Sync all'}
    </button>
  </div>

  <div class="filters">
    <input type="search" placeholder="Name, designation or NORAD" bind:value={f.q} aria-label="Search the catalog" data-testid="catalog-search" />
    <button class="chip" class:on={f.ic910} onclick={() => (f.ic910 = !f.ic910)} aria-pressed={f.ic910} data-testid="filter-ic910"
      title="Uplink and downlink both on 2 m / 70 cm / 23 cm, on different bands">IC-910</button>
    <button class="chip" class:on={f.rx} onclick={() => (f.rx = !f.rx)} aria-pressed={!!f.rx} disabled={!f.ic910}
      title="Also satellites the IC-910 can only listen to">+ receive only</button>
    <button class="chip" class:on={f.alive} onclick={() => (f.alive = !f.alive)} aria-pressed={f.alive}>alive</button>
    <button class="chip" class:on={f.has_tle} onclick={() => (f.has_tle = !f.has_tle)} aria-pressed={!!f.has_tle}>with orbit</button>
    <button class="chip" class:on={f.mine} onclick={() => (f.mine = !f.mine)} aria-pressed={!!f.mine}>in my list</button>
    <select bind:value={f.mode} aria-label="Mode">
      <option value="">any mode</option><option value="fm">FM</option><option value="ssb">SSB</option>
      <option value="cw">CW</option><option value="data">data</option>
    </select>
    <select bind:value={f.type} aria-label="Type">
      <option value="">any type</option><option value="Transponder">transponder</option>
      <option value="Transceiver">transceiver</option><option value="Transmitter">transmitter</option>
    </select>
    <select bind:value={f.band} aria-label="Band">
      <option value="">any band</option>
      {#each ['10m', '2m', '70cm', '23cm', '13cm', '3cm'] as b (b)}<option value={b}>{b}</option>{/each}
    </select>
    <select bind:value={f.status} aria-label="Status">
      <option value="in orbit">in orbit</option><option value="future">future</option><option value="">any status</option>
    </select>
  </div>

  {#if message}<p class="msg" role="status">{message}</p>{/if}
  {#if error}<p class="err" role="alert">{error}</p>{/if}

  <p class="muted small">{total} satellite{total === 1 ? '' : 's'}{total > entries.length ? ` (showing ${entries.length})` : ''}</p>
  <table class="list cat" data-testid="catalog-list">
    <thead><tr><th>Satellite</th><th>Matching transmitters</th><th>IC-910</th><th>Orbit</th><th></th></tr></thead>
    <tbody>
      {#each entries as e (e.norad_id)}
        <tr>
          <td>
            <button class="link" onclick={() => (open = open === e.norad_id ? null : e.norad_id)} aria-expanded={open === e.norad_id}>
              <strong>{e.designation || e.name}</strong>
            </button>
            <div class="muted small">{e.designation ? e.name + ' · ' : ''}NORAD {e.norad_id}{e.countries ? ` · ${e.countries}` : ''}</div>
          </td>
          <td class="small">
            {#each shownTx(e).slice(0, 3) as t (t.uuid)}
              <div><span class="mode">{t.mode || '?'}</span> <span class="mono">{linkText(t)}</span></div>
            {/each}
            {#if shownTx(e).length > 3}<div class="muted">+{shownTx(e).length - 3} more</div>{/if}
          </td>
          <td>
            {#if e.ic910 === 'duplex'}<span class="badge ok">duplex</span>
            {:else if e.ic910 === 'simplex'}<span class="badge ok">simplex</span>
            {:else if e.ic910 === 'rx'}<span class="badge">listen</span>{/if}
          </td>
          <td class="small">{e.has_tle ? '✓' : '—'}</td>
          <td class="act">
            {#if e.my_id}
              <span class="muted small">in my list</span>
              <button class="btn" onclick={() => add(e, true)} disabled={busy === e.norad_id || !e.ic910}
                title="Replace my entry with the SatNOGS data (keeps it up to date)">Update</button>
            {:else}
              <button class="btn primary" onclick={() => add(e)} disabled={busy === e.norad_id || !e.ic910}
                data-testid="add-{e.norad_id}"
                title={e.ic910 === 'duplex' || e.ic910 === 'simplex' ? 'Add with its transponders and beacons' : e.ic910 === 'rx' ? 'Add to listen (beacons, telemetry)' : 'Nothing the IC-910 can receive'}>
                {busy === e.norad_id ? '…' : e.ic910 === 'rx' ? '+ Add (listen)' : '+ Add'}
              </button>
            {/if}
          </td>
        </tr>
        {#if open === e.norad_id}
          <tr class="detail">
            <td colspan="5">
              <table class="list inner">
                <thead><tr><th>Transmitter</th><th>Type</th><th>Mode</th><th>Uplink MHz</th><th>Downlink MHz</th><th>Status</th><th>IC-910</th></tr></thead>
                <tbody>
                  {#each e.transmitters as t (t.uuid)}
                    <tr class:dim={!t.alive || t.status !== 'active'}>
                      <td>{t.description}</td>
                      <td>{t.type}{t.invert ? ' (inverting)' : ''}</td>
                      <td>{t.uplink_mode ? `${t.uplink_mode}/` : ''}{t.mode ?? ''}{t.baud ? ` ${t.baud} Bd` : ''}</td>
                      <td class="mono">{mhz(t.uplink_low, t.uplink_high)}</td>
                      <td class="mono">{mhz(t.downlink_low, t.downlink_high)}{t.downlink_drift ? ` (drift ${t.downlink_drift} ppb)` : ''}</td>
                      <td>{t.alive && t.status === 'active' ? 'active' : t.status}</td>
                      <td>{t.ic910 === 'duplex' || t.ic910 === 'simplex' ? t.ic910 : t.ic910 === 'rx' ? 'listen' : ''}</td>
                    </tr>
                  {/each}
                </tbody>
              </table>
              <p class="muted small">
                {#if e.website}<a href={e.website} target="_blank" rel="noreferrer">{e.website}</a> · {/if}
                Data: SatNOGS DB (CC BY-SA 4.0){e.tle_epoch ? ` · elements epoch ${new Date(e.tle_epoch).toISOString().slice(0, 16).replace('T', ' ')} UTC` : ''}
              </p>
            </td>
          </tr>
        {/if}
      {:else}
        <tr><td colspan="5" class="muted">{status && status.satellites === 0 ? 'The catalog is empty — press Sync all.' : 'Nothing matches these filters.'}</td></tr>
      {/each}
    </tbody>
  </table>
  {#if total > entries.length}
    <button class="btn more" onclick={() => load(true)}>Show more</button>
  {/if}
</div>

<style>
  .catalog {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .syncline,
  .filters {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }
  .spacer {
    flex: 1;
  }
  .filters input[type='search'] {
    min-width: 220px;
    flex: 1;
  }
  .chip {
    border: 1px solid var(--line);
    background: var(--surface-2);
    border-radius: 14px;
    padding: 4px 12px;
    cursor: pointer;
    font-size: 13px;
  }
  .chip.on {
    border-color: var(--accent);
    color: var(--accent);
    font-weight: 600;
  }
  .chip:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .small {
    font-size: 12px;
  }
  .mode {
    font-weight: 600;
  }
  .badge {
    font-size: 11px;
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 0 8px;
    white-space: nowrap;
  }
  .badge.ok {
    color: var(--ok);
    border-color: var(--ok);
  }
  .act {
    white-space: nowrap;
    text-align: right;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    cursor: pointer;
    text-align: left;
  }
  .detail > td {
    background: var(--surface-2);
  }
  .inner {
    font-size: 12px;
  }
  .dim td {
    opacity: 0.55;
  }
  .msg {
    color: var(--ok);
    margin: 0;
  }
  .err,
  .bad {
    color: var(--bad);
    margin: 0;
  }
  .more {
    align-self: center;
  }
</style>
