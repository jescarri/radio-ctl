<script lang="ts">
  // TNC for a satellite pass (ADR-0001 §6): start Direwolf with a satellite
  // profile (sat-1200: ISS/ARISS and other 1200 bps FM digipeaters). The
  // tracker keeps Doppler on both receivers; the TNC decodes the downlink on
  // MAIN and its uplink goes out through satellite mode.
  import type { Radio } from '../../lib/radio.svelte';
  import type { Transponder } from '../../lib/types';

  let { radio, tp }: { radio: Radio; tp: Transponder | null } = $props();
  let profile = $state('sat-1200');
  const st = $derived(radio.tnc);
  const satProfiles = $derived((st?.profiles ?? []).filter((p) => p.satellite));
  const looksData = $derived(!!tp && /aprs|packet|digi|data|afsk|1200|bbs/i.test(`${tp.name} ${tp.notes ?? ''} ${tp.downlink_mode}`));
  const on = $derived(st?.state === 'running' || st?.state === 'starting' || st?.state === 'restarting');
  const tracking = $derived(['waiting', 'tracking', 'paused'].includes(radio.tracking?.state ?? ''));

  async function set(enabled: boolean) {
    const r = await radio.run('TNC', () => radio.api.putTNC({ enabled, profile }));
    if (r) radio.tnc = r;
  }
</script>

{#if st?.available}
  <section class="card" aria-label="TNC for this pass" data-testid="pass-tnc">
    <h3>TNC</h3>
    <div class="row">
      <select bind:value={profile} aria-label="TNC profile">
        {#each satProfiles as p (p.name)}<option value={p.name}>{p.name}</option>{/each}
      </select>
      {#if on && st?.profile === profile}
        <span class="state">{st.state} · heard {st.heard}</span>
        <button onclick={() => set(false)}>■ Stop TNC</button>
      {:else}
        <button onclick={() => set(true)} data-testid="pass-tnc-start">▶ Start TNC{on ? ` (replaces ${st?.profile})` : ''}</button>
      {/if}
      <a href="#tnc">TNC tab →</a>
    </div>
    {#if !tracking}
      <p class="warn small" data-testid="pass-tnc-hint">Press ▶ Track first: the tracker sets satellite mode, both frequencies and Doppler for the TNC.</p>
    {:else if on && st?.radio?.length}
      <p class="warn small">{st.radio.join(' · ')}</p>
    {/if}
    <p class="muted small">
      {satProfiles.find((p) => p.name === profile)?.description}
      {#if looksData}This channel looks like a data channel.{/if}
    </p>
  </section>
{/if}

<style>
  .row {
    display: flex;
    gap: 10px;
    align-items: center;
    flex-wrap: wrap;
  }
  select,
  button {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 4px 10px;
  }
  .state {
    color: var(--ok);
    font-size: 13px;
  }
  .muted {
    color: var(--dim);
  }
  .warn {
    color: var(--warn);
    margin: 4px 0 0;
  }
  .small {
    font-size: 12px;
  }
  h3 {
    margin: 0 0 6px;
  }
</style>
