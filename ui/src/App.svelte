<script lang="ts">
  import { onMount } from 'svelte';
  import AudioBar from './components/audio/AudioBar.svelte';
  import EventLog from './components/common/EventLog.svelte';
  import FrontPanel from './components/radio/FrontPanel.svelte';
  import RepeaterConsole from './components/repeaters/RepeaterConsole.svelte';
  import SatelliteConsole from './components/satellites/SatelliteConsole.svelte';
  import SettingsPanel from './components/settings/SettingsPanel.svelte';
  import TrackingConsole from './components/tracking/TrackingConsole.svelte';
  import { radio } from './lib/radio.svelte';
  import { theme } from './lib/theme.svelte';

  const TABS = [
    { id: 'radio', label: 'Radio' },
    { id: 'repeaters', label: 'Repeaters' },
    { id: 'satellites', label: 'Satellites' },
    { id: 'tracking', label: 'Tracking' },
    { id: 'tnc', label: 'TNC' },
    { id: 'settings', label: 'Settings' },
  ] as const;
  type Tab = (typeof TABS)[number]['id'];
  /** Tabs where the radio is operated (receive/transmit): they show the radio panel. */
  const OPERATING = new Set<Tab>(['radio', 'tracking', 'tnc']);

  function fromHash(): Tab {
    const h = location.hash.slice(1);
    return (TABS.some((t) => t.id === h) ? h : 'radio') as Tab;
  }
  let tab = $state<Tab>(fromHash());

  onMount(() => {
    radio.connect();
    const onHash = () => (tab = fromHash());
    window.addEventListener('hashchange', onHash);
    return () => {
      window.removeEventListener('hashchange', onHash);
      radio.close();
    };
  });

  const themeIcon = $derived(theme.choice === 'system' ? 'Auto' : theme.choice === 'dark' ? '☾' : '☀');
</script>

<header>
  <div class="title">
    <strong>radio-ctl</strong>
    <span class="muted">{radio.info?.model ?? 'IC-910'} · {radio.info?.device ?? ''}</span>
  </div>
  <nav aria-label="Sections">
    {#each TABS as t (t.id)}
      <a href="#{t.id}" class:active={tab === t.id} aria-current={tab === t.id ? 'page' : undefined}>{t.label}</a>
    {/each}
  </nav>
  <div class="status">
    <span class="conn" class:on={radio.connected} data-testid="connection">
      <span class="dot"></span>{radio.connected ? 'connected' : 'offline'}
    </span>
    <button class="theme" onclick={() => theme.cycle()} title="Theme: {theme.choice} (click to change)" data-testid="theme-toggle">
      {themeIcon}<span class="sr-only"> theme: {theme.choice}</span>{#if theme.choice !== 'system'} {theme.choice}{/if}
    </button>
  </div>
</header>

<main>
  <!-- UI constraint (docs/DESIGN.md): the radio panel is shown only on the
       tabs where the radio is operated (Radio, Tracking, TNC); configuration
       tabs (Repeaters, Satellites, Settings) have none. There is one front
       panel, owned by the shell; a tab that needs it elsewhere (Tracking:
       after satellite, channel and tone) is handed it to place, never a copy. -->
  {#snippet radioPanel()}<FrontPanel {radio} />{/snippet}
  <!-- Browser audio: always mounted so listening survives tab changes; PTT
       only where the radio is operated. -->
  <AudioBar {radio} transmit={OPERATING.has(tab)} />
  {#if OPERATING.has(tab) && tab !== 'tracking'}{@render radioPanel()}{/if}
  {#if tab === 'radio'}
    <EventLog {radio} />
  {:else if tab === 'repeaters'}
    <RepeaterConsole {radio} />
  {:else if tab === 'satellites'}
    <SatelliteConsole {radio} />
  {:else if tab === 'tracking'}
    <TrackingConsole {radio} {radioPanel} />
  {:else if tab === 'tnc'}
    <!-- Loaded on demand: the map library is the biggest part of the bundle. -->
    {#await import('./components/tnc/TNCConsole.svelte') then m}
      <m.default {radio} />
    {/await}
  {:else}
    <SettingsPanel {radio} />
  {/if}
</main>

<style>
  header {
    display: flex;
    align-items: center;
    gap: 18px;
    padding: 10px 20px;
    border-bottom: 1px solid var(--line);
    background: var(--surface);
    position: sticky;
    top: 0;
    z-index: 10;
    flex-wrap: wrap;
  }
  .title {
    display: flex;
    gap: 10px;
    align-items: baseline;
  }
  nav {
    display: flex;
    gap: 4px;
  }
  nav a {
    color: var(--dim);
    text-decoration: none;
    padding: 6px 12px;
    border-radius: 6px;
    font-weight: 600;
  }
  nav a:hover {
    color: var(--fg);
  }
  nav a.active {
    color: var(--fg);
    background: var(--surface-2);
    box-shadow: inset 0 -2px 0 var(--accent);
  }
  .status {
    margin-left: auto;
    display: flex;
    gap: 12px;
    align-items: center;
  }
  .conn {
    display: flex;
    gap: 6px;
    align-items: center;
    color: var(--bad);
    font-size: 13px;
  }
  .conn.on {
    color: var(--ok);
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: currentColor;
  }
  .theme {
    background: var(--surface-2);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 4px 10px;
    cursor: pointer;
  }
  main {
    padding: 16px 20px 40px;
    max-width: 1500px;
    margin: 0 auto;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
</style>
