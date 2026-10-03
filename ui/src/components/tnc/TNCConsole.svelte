<script lang="ts">
  // TNC mode (ADR-0001): Direwolf supervised by radio-ctl. Controls and
  // status on top; APRS map, messages, monitor, connected-mode terminal and
  // the Direwolf log below. The radio itself is operated from the shell's
  // front panel above this tab; the Radio row says what the TNC sets on it
  // (MAIN frequency, FM, simplex, no tone) and what is wrong with it now.
  import { onMount } from 'svelte';
  import type { Radio } from '../../lib/radio.svelte';
  import { TNCData } from '../../lib/tnc.svelte';
  import APRSMap from './APRSMap.svelte';
  import Messages from './Messages.svelte';
  import Monitor from './Monitor.svelte';
  import Terminal from './Terminal.svelte';

  let { radio }: { radio: Radio } = $props();
  // The shell passes one Radio for the page's lifetime.
  // svelte-ignore state_referenced_locally
  const data = new TNCData(radio);
  const views = ['map', 'messages', 'monitor', 'terminal', 'log'] as const;
  let view = $state<(typeof views)[number]>('map');
  let profile = $state('aprs-1200');
  let log = $state<string[]>([]);
  let beaconText = $state('radio-ctl');

  const st = $derived(radio.tnc);
  const running = $derived(st?.state === 'running');
  const active = $derived(st?.state === 'running' || st?.state === 'starting' || st?.state === 'restarting');
  const selProfile = $derived(st?.profiles?.find((p) => p.name === profile));

  // Follow the server's profile only when it changes, so a selection sticks.
  let serverProfile: string | undefined;
  $effect(() => {
    const p = st?.profile;
    if (p && p !== serverProfile) {
      serverProfile = p;
      profile = p;
    }
  });

  // Frequencies of the selected profile, in MHz for editing ('' = keep the
  // radio's frequency / SUB untouched).
  let mainMHz = $state('');
  let subMHz = $state('');
  let freqKey = '';
  $effect(() => {
    const f = st?.profile_frequencies?.[profile];
    const key = `${profile}:${f?.main_hz}:${f?.sub_hz}`;
    if (key !== freqKey) {
      freqKey = key;
      mainMHz = f?.main_hz ? (f.main_hz / 1e6).toFixed(4) : '';
      subMHz = f?.sub_hz ? (f.sub_hz / 1e6).toFixed(4) : '';
    }
  });
  const toHz = (v: string) => (v.trim() === '' ? 0 : Math.round(parseFloat(v) * 1e6));

  let radioMsg = $state('');
  async function saveFreqs(): Promise<boolean> {
    radioMsg = '';
    const main_hz = toHz(mainMHz), sub_hz = toHz(subMHz);
    if (Number.isNaN(main_hz) || Number.isNaN(sub_hz)) {
      radioMsg = 'frequencies are in MHz, e.g. 144.390';
      return false;
    }
    try {
      radio.tnc = await radio.api.putTNC({ profile, main_hz, sub_hz });
      return true;
    } catch (e) {
      radioMsg = (e as Error).message;
      return false;
    }
  }
  async function tune() {
    radioMsg = '';
    if (!(await saveFreqs())) return;
    try {
      radio.tnc = await radio.api.tncTune();
    } catch (e) {
      radioMsg = (e as Error).message;
    }
  }

  onMount(() => {
    data.start();
    const poll = () =>
      radio.api
        .tnc()
        .then((s) => (radio.tnc = s))
        .catch(() => {});
    poll();
    // The radio checks follow the dial: refresh while the tab is open.
    const t = setInterval(poll, 2000);
    return () => {
      clearInterval(t);
      data.stop();
    };
  });

  $effect(() => {
    if (view !== 'log') return;
    const load = () =>
      radio.api
        .tncLog()
        .then((r) => (log = r.lines))
        .catch(() => {});
    load();
    const t = setInterval(load, 2000);
    return () => clearInterval(t);
  });

  let startError = $state('');
  async function setTNC(enabled: boolean) {
    startError = '';
    if (enabled && !selProfile?.satellite && !(await saveFreqs())) return;
    try {
      radio.tnc = await radio.api.putTNC({ enabled, profile });
    } catch (e) {
      startError = (e as Error).message;
    }
  }

  async function mayTransmit(on: boolean) {
    const r = await radio.run('TNC transmit', () => radio.api.putTX({ tnc_enabled: on }));
    if (r) radio.tx = r;
    const s = await radio.api.tnc().catch(() => null);
    if (s) radio.tnc = s;
  }

  async function beacon() {
    await radio.run('beacon', () => radio.api.tncBeacon(beaconText));
  }

  const levelClass = (l: number) => (l === 0 ? '' : l < 20 || l > 80 ? 'bad' : l < 35 || l > 65 ? 'warn' : 'ok');
</script>

<section class="tnc" aria-label="TNC" data-testid="tnc">
  <div class="bar">
    <div class="state {st?.state ?? 'stopped'}" data-testid="tnc-state">
      <span class="dot"></span>
      {st?.state ?? 'stopped'}{st?.version ? ` · AGW ${st.version}` : ''}{st?.callsign ? ` · ${st.callsign}` : ''}
    </div>
    <label>
      Profile
      <select bind:value={profile} disabled={!st?.available} data-testid="tnc-profile">
        {#each st?.profiles ?? [] as p (p.name)}
          <option value={p.name} title={p.description}>{p.name}</option>
        {/each}
      </select>
    </label>
    {#if running || st?.state === 'starting' || st?.state === 'restarting'}
      <button onclick={() => setTNC(true)} disabled={!st?.available}>Restart</button>
      <button onclick={() => setTNC(false)} data-testid="tnc-stop">■ Stop TNC</button>
    {:else}
      <button onclick={() => setTNC(true)} disabled={!st?.available} data-testid="tnc-start">▶ Start TNC</button>
    {/if}
    <label class="chk" title="Allow the TNC to key the radio (also needs --allow-transmit, TX enabled and a callsign)">
      <input type="checkbox" checked={!!radio.tx?.tnc_enabled} disabled={!radio.tx?.available}
        onchange={(e) => mayTransmit((e.currentTarget as HTMLInputElement).checked)} data-testid="tnc-may-transmit" />
      TNC may transmit
    </label>
    <div class="levels" title="Direwolf receive audio level (≈ 50 is ideal)">
      {#each ['MAIN', 'SUB'] as name, i (name)}
        {@const l = st?.levels?.[i]}
        <span class="lv {levelClass(l?.level ?? 0)}">{name} {l?.level ?? '–'}{l?.from ? ` (${l.from})` : ''}</span>
      {/each}
    </div>
    <span class="muted">heard {st?.heard ?? 0} · sent {st?.sent ?? 0}</span>
  </div>
  {#if !st?.available}
    <p class="warn">The TNC needs audio: start radio-ctl with <code>--audio-capture</code> (and <code>--audio-playback</code> to transmit).</p>
  {:else if st?.message}
    <p class="warn" data-testid="tnc-message">{st.message}</p>
  {/if}
  {#if startError}
    <p class="err" data-testid="tnc-error">{startError}</p>
  {/if}
  {#if running && st?.tx_blocked}
    <p class="muted" data-testid="tnc-tx-blocked">Receive only: {st.tx_blocked}.</p>
  {/if}
  {#if st?.profiles}
    <p class="muted small">{selProfile?.description}</p>
  {/if}

  {#if st?.available}
    <div class="radio" data-testid="tnc-radio">
      <strong>Radio</strong>
      {#if selProfile?.satellite}
        <span class="muted">
          Frequencies come from the satellite tracker: on the <a href="#tracking">Tracking</a> page pick the satellite and its
          packet/APRS channel and press ▶ Track (satellite mode, Doppler on both bands), then start this profile from the TNC card there.
        </span>
      {:else}
        <label>MAIN <span class="muted">TX + RX</span>
          <input bind:value={mainMHz} inputmode="decimal" size="9" placeholder="as tuned" data-testid="tnc-main-mhz" /> MHz</label>
        <label>SUB <span class="muted">RX only, other band</span>
          <input bind:value={subMHz} inputmode="decimal" size="9" placeholder="not set" data-testid="tnc-sub-mhz" /> MHz</label>
        <button onclick={saveFreqs} data-testid="tnc-save-freqs">Save</button>
        {#if active}<button onclick={tune} data-testid="tnc-tune">Tune radio</button>{/if}
        <span class="muted small">Starting the TNC sets the radio: satellite mode off, MAIN on this frequency in FM, simplex, no tone. MAIN transmits; SUB only listens.</span>
      {/if}
    </div>
    {#if radioMsg}<p class="err" data-testid="tnc-radio-error">{radioMsg}</p>{/if}
    {#if active && st?.radio?.length}
      <ul class="checks" data-testid="tnc-radio-checks">
        {#each st.radio as w (w)}<li>⚠ {w}</li>{/each}
      </ul>
    {:else if running}
      <p class="ok small" data-testid="tnc-radio-ready">Radio ready for {profile}.</p>
    {/if}
  {/if}

  <nav class="views" aria-label="TNC views">
    {#each views as v (v)}
      <button class:active={view === v} onclick={() => (view = v)} data-testid="tnc-view-{v}">{v}</button>
    {/each}
    {#if view === 'map'}
      <span class="beacon">
        <input bind:value={beaconText} maxlength="43" aria-label="Beacon comment" />
        <button onclick={beacon} disabled={!running || !!st?.tx_blocked} title="Send the station position (Tracking page station)">Beacon</button>
      </span>
    {/if}
  </nav>

  {#if view === 'map'}
    <APRSMap {data} {radio} />
  {:else if view === 'messages'}
    <Messages {data} {radio} />
  {:else if view === 'monitor'}
    <Monitor {data} />
  {:else if view === 'terminal'}
    <Terminal {data} {radio} />
  {:else}
    <pre class="log" data-testid="tnc-log">{log.join('\n')}</pre>
  {/if}
</section>

<style>
  .tnc {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
    align-items: center;
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 8px 12px;
  }
  .state {
    display: flex;
    gap: 6px;
    align-items: center;
    font-weight: 600;
    color: var(--dim);
  }
  .state.running {
    color: var(--ok);
  }
  .state.failed,
  .state.restarting {
    color: var(--bad);
  }
  .state.starting {
    color: var(--warn);
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: currentColor;
  }
  button,
  select,
  input {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 4px 10px;
  }
  button {
    cursor: pointer;
  }
  button:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
  .chk {
    display: flex;
    gap: 6px;
    align-items: center;
    font-size: 13px;
  }
  .levels {
    display: flex;
    gap: 8px;
    font-size: 12px;
  }
  .lv.ok {
    color: var(--ok);
  }
  .lv.warn {
    color: var(--warn);
  }
  .lv.bad {
    color: var(--bad);
  }
  .views {
    display: flex;
    gap: 4px;
    align-items: center;
  }
  .views button {
    text-transform: capitalize;
  }
  .views button.active {
    box-shadow: inset 0 -2px 0 var(--accent);
  }
  .beacon {
    margin-left: auto;
    display: flex;
    gap: 6px;
  }
  .log {
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 10px;
    max-height: 520px;
    overflow: auto;
    font-size: 12px;
  }
  .muted {
    color: var(--dim);
    margin: 0;
    font-size: 13px;
  }
  .small {
    font-size: 12px;
  }
  .warn {
    color: var(--warn);
    margin: 0;
  }
  .err {
    color: var(--bad);
    margin: 0;
  }
  .radio {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    align-items: center;
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 8px 12px;
    font-size: 13px;
  }
  .radio label {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  .checks {
    margin: 0;
    padding-left: 18px;
    color: var(--warn);
    font-size: 13px;
  }
  .ok {
    color: var(--ok);
    margin: 0;
  }
</style>
