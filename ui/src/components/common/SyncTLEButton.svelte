<script lang="ts">
  import { onMount } from 'svelte';
  import type { Radio } from '../../lib/radio.svelte';
  import type { CatalogStatus } from '../../lib/types';

  // Refreshes the orbital elements (CelesTrak) now, and says how fresh they
  // are. The daemon also refreshes them every 12 hours on its own.
  let { radio }: { radio: Radio } = $props();

  let status = $state<CatalogStatus | null>(null);
  let busy = $state(false);
  let result = $state('');
  let failed = $state(false);

  async function loadStatus() {
    try {
      status = await radio.api.catalogStatus();
    } catch {
      status = null;
    }
  }
  onMount(loadStatus);
  $effect(() => {
    void radio.orbitVersion;
    loadStatus();
  });

  const age = $derived.by(() => {
    const at = status?.tle.synced_at;
    if (!at) return 'never synced';
    const m = (Date.now() - Date.parse(at)) / 60_000;
    if (m < 60) return `synced ${Math.max(1, Math.round(m))} min ago`;
    if (m < 48 * 60) return `synced ${Math.round(m / 60)} h ago`;
    return `synced ${Math.round(m / 1440)} days ago`;
  });

  async function sync() {
    busy = true;
    result = '';
    failed = false;
    try {
      const r = await radio.api.syncCatalog('tle');
      status = r.status;
      result = `${r.status.tle.count} element sets fetched`;
    } catch (e) {
      failed = true;
      result = (e as Error).message;
      loadStatus();
    } finally {
      busy = false;
    }
  }
</script>

<span class="sync">
  <button
    class="btn"
    onclick={sync}
    disabled={busy || status?.offline}
    title={status?.offline ? 'The daemon runs with --sat-sync=false (no network)' : 'Fetch the latest orbital elements from CelesTrak'}
    data-testid="sync-tle"
  >
    {busy ? 'Syncing…' : '⟳ Sync TLEs'}
  </button>
  <span class="muted small" class:bad={failed || (status && !status.tle.ok && !!status.tle.attempted)} data-testid="sync-tle-status" aria-live="polite">
    {#if result}{result}{:else if status?.offline}offline{:else if status}{status.tles} sets, {age}{/if}
  </span>
</span>

<style>
  .sync {
    display: inline-flex;
    gap: 8px;
    align-items: center;
  }
  .small {
    font-size: 12px;
  }
  .bad {
    color: var(--bad);
  }
</style>
