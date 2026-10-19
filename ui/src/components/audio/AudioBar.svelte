<script lang="ts">
  // Browser audio and push-to-talk (ADR-0002). Owned by the app shell, like
  // the front panel, so listening and PTT work the same on every tab.
  import { onMount } from 'svelte';
  import { audioLink, meterPct, type AudioLink } from '../../lib/audio.svelte';
  import { isEditable } from '../../lib/keyboard';
  import type { Radio } from '../../lib/radio.svelte';

  // transmit: PTT is offered (operating tabs only).
  let { radio, link = audioLink, transmit = true }: { radio: Radio; link?: AudioLink; transmit?: boolean } = $props();

  $effect(() => {
    if (!transmit) link.pttUp();
  });

  let open = $state(false);
  let callsign = $state('');

  const enabled = $derived(!!radio.audio?.enabled);
  const status = $derived(radio.audio?.status);
  const tx = $derived(radio.tx);
  const names = ['MAIN', 'SUB'] as const;

  // Follow the server's callsign only when it changes, so typing is kept.
  let serverCall: string | undefined;
  $effect(() => {
    const c = tx?.callsign ?? '';
    if (c !== serverCall) {
      serverCall = c;
      callsign = c;
    }
  });

  // Entering or leaving satellite mode (radio or tracker) applies the
  // preset once; the operator can still change it afterwards.
  let lastSat: boolean | undefined;
  $effect(() => {
    const s = status?.sat_mode;
    if (s !== undefined && s !== lastSat) {
      lastSat = s;
      link.setSatPreset(s);
    }
  });

  async function saveTX(v: { enabled?: boolean; tnc_enabled?: boolean; callsign?: string }) {
    const r = await radio.run('transmit settings', () => radio.api.putTX(v));
    if (r) radio.tx = r;
  }

  async function setGate(band: 'main' | 'sub', mode: 'auto' | 'open') {
    await radio.run('audio gate', () => radio.api.setGate(band, mode));
  }

  const txLabel = $derived(
    link.tx === 'on' ? 'ON AIR' : link.tx === 'keying' ? 'keying…' : link.tx === 'denied' ? 'refused' : 'PTT',
  );

  onMount(() => {
    // Space (held) is push-to-talk while a microphone session is up. It is
    // not a front-panel key, and form fields keep their spaces.
    const usable = (e: KeyboardEvent) =>
      transmit && e.code === 'Space' && link.state === 'connected' && link.mic && !isEditable(e.target) && !e.ctrlKey && !e.altKey && !e.metaKey;
    const down = (e: KeyboardEvent) => {
      if (!usable(e)) return;
      e.preventDefault();
      if (!e.repeat) link.pttDown();
    };
    const up = (e: KeyboardEvent) => {
      if (e.code !== 'Space' || !link.mic || !transmit) return;
      e.preventDefault();
      link.pttUp();
    };
    const release = () => link.pttUp();
    const vis = () => document.visibilityState === 'hidden' && link.pttUp();
    window.addEventListener('keydown', down);
    window.addEventListener('keyup', up);
    window.addEventListener('blur', release);
    document.addEventListener('visibilitychange', vis);
    return () => {
      window.removeEventListener('keydown', down);
      window.removeEventListener('keyup', up);
      window.removeEventListener('blur', release);
      document.removeEventListener('visibilitychange', vis);
      link.disconnect();
    };
  });
</script>

{#if enabled}
  <section class="audio" aria-label="Audio" data-testid="audio-bar">
    <div class="row">
      <div class="conn">
        {#if link.state === 'connected' || link.state === 'connecting'}
          <button onclick={() => link.disconnect()} data-testid="audio-hangup">■ Stop audio</button>
        {:else}
          <button onclick={() => link.connect(false)} disabled={!radio.audio?.webrtc} data-testid="audio-listen">▶ Listen</button>
          <button
            onclick={() => link.connect(true)}
            disabled={!radio.audio?.webrtc || !link.micAllowed}
            title={link.micAllowed ? 'Listen and send the microphone (needed to transmit)' : 'The microphone needs HTTPS (or localhost)'}
            data-testid="audio-listen-mic">🎙 Listen + mic</button
          >
        {/if}
        <span class="state {link.state}" data-testid="audio-state"
          >{link.state === 'error' ? `error: ${link.error}` : link.state}{link.mic ? ' · mic' : ''}</span
        >
      </div>

      {#each [0, 1] as i (i)}
        {@const b = status?.bands[i]}
        <div class="band" data-testid="audio-band-{i === 0 ? 'main' : 'sub'}">
          <span class="name">{names[i]}</span>
          <span
            class="led"
            class:on={b?.gate_open}
            title={b
              ? `squelch ${b.squelch_open ? 'open' : 'closed'} (${status?.squelch_source}); gate ${b.gate_open ? 'open' : 'closed'}${status?.sat_mode ? ' — satellite mode: always open' : ''}${b.override === 'open' ? ' — gate off' : ''}`
              : ''}
            data-testid="audio-gate-{i === 0 ? 'main' : 'sub'}"
          ></span>
          <span class="meter" title="{b?.level.rms_dbfs.toFixed(0)} dBFS"
            ><span class="fill" class:clip={b?.level.clip} style="width: {meterPct(b?.level.rms_dbfs)}%"></span></span
          >
          <button class="small" class:active={link.bands[i].muted} onclick={() => link.toggleMute(i)} aria-pressed={link.bands[i].muted}
            >{link.bands[i].muted ? 'muted' : 'mute'}</button
          >
          <input
            type="range" min="0" max="1.5" step="0.05" aria-label="{names[i]} volume"
            value={link.bands[i].gain}
            oninput={(e) => link.setGain(i, +(e.currentTarget as HTMLInputElement).value)}
          />
          <input
            class="pan" type="range" min="-1" max="1" step="0.1" aria-label="{names[i]} pan"
            value={link.bands[i].pan}
            oninput={(e) => link.setPan(i, +(e.currentTarget as HTMLInputElement).value)}
          />
        </div>
      {/each}

      <label class="sat" title="Satellite: hear the downlink (MAIN), mute SUB">
        <input type="checkbox" checked={link.satPreset} onchange={(e) => link.setSatPreset((e.currentTarget as HTMLInputElement).checked)} />
        SAT
      </label>

      {#if transmit}
      <div class="ptt">
        <button
          class="pttbtn {link.tx}"
          disabled={!tx?.ready || !link.mic || link.state !== 'connected'}
          title={!tx?.ready ? (tx?.blocked ?? 'transmit unavailable') : !link.mic ? 'connect with the microphone' : 'Hold to talk (or hold Space)'}
          onpointerdown={(e) => {
            (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
            link.pttDown();
          }}
          onpointerup={() => link.pttUp()}
          onpointercancel={() => link.pttUp()}
          onlostpointercapture={() => link.pttUp()}
          data-testid="ptt">{txLabel}</button
        >
        {#if link.tx === 'denied' && link.txReason}<span class="why" data-testid="ptt-reason">{link.txReason}</span>{/if}
      </div>
      {/if}

      <button class="small more" onclick={() => (open = !open)} aria-expanded={open} data-testid="audio-settings-toggle">
        TX {tx?.enabled ? 'armed' : 'off'} ▾
      </button>
    </div>

    {#if open}
      <div class="details" data-testid="audio-settings">
        <div class="col">
          <h4>Transmit</h4>
          {#if !tx?.allow_transmit}
            <p class="warn">The daemon was started without <code>--allow-transmit</code>: receive only.</p>
          {/if}
          <label>
            <input type="checkbox" checked={!!tx?.enabled} disabled={!tx?.available} data-testid="tx-enable"
              onchange={(e) => saveTX({ enabled: (e.currentTarget as HTMLInputElement).checked })} />
            TX enabled (this session of the daemon)
          </label>
          <label>
            <input type="checkbox" checked={!!tx?.tnc_enabled} disabled={!tx?.available} data-testid="tnc-enable"
              onchange={(e) => saveTX({ tnc_enabled: (e.currentTarget as HTMLInputElement).checked })} />
            TNC may transmit (Direwolf via the TNC rigctld)
          </label>
          <form class="call" onsubmit={(e) => { e.preventDefault(); saveTX({ callsign }); }}>
            <label>Callsign <input bind:value={callsign} placeholder="required to transmit" size="10" data-testid="callsign" /></label>
            <button type="submit">Save</button>
          </form>
          <p class="muted" data-testid="tx-blocked">
            {#if tx?.lease}On air: {tx.lease.owner}{:else if tx?.ready}Ready to transmit.{:else}{tx?.blocked ?? 'Transmit unavailable.'}{/if}
            Time-out: voice {tx?.voice_tot_s ?? '–'} s, data {tx?.data_tot_s ?? '–'} s.
          </p>
        </div>
        <div class="col">
          <h4>Squelch gates</h4>
          {#each ['main', 'sub'] as const as band, i (band)}
            <label>
              <input type="checkbox" checked={status?.bands[i].override === 'open'}
                onchange={(e) => setGate(band, (e.currentTarget as HTMLInputElement).checked ? 'open' : 'auto')} />
              {names[i]} gate off (always hear the band)
            </label>
          {/each}
          <p class="muted">
            Source: {status?.squelch_source === 'ftdi' ? 'hardware (radio SQL lines)' : (status?.squelch_source ?? '–')}{status?.squelch_source === 'software'
              ? ` (hiss MAIN ${status?.bands[0].hiss_dbfs?.toFixed(0) ?? '–'} / SUB ${status?.bands[1].hiss_dbfs?.toFixed(0) ?? '–'} dBFS)`
              : ''}. Satellite mode opens both gates.
          </p>
        </div>
        <div class="col">
          <h4>Devices</h4>
          <p class="muted">
            RX {status?.capture} ({status?.backend}) {status?.running ? '✓' : '✗'}{status?.error ? ` — ${status.error}` : ''}<br />
            TX {status?.playback || 'none (receive only)'} {status?.tx.running ? '✓' : ''}{status?.tx.error ? ` — ${status.tx.error}` : ''}<br />
            TX level {status?.tx.level.peak_dbfs.toFixed(0)} dBFS peak{status?.tx.source ? ` · source ${status.tx.source}` : ''}
          </p>
          {#if !link.micAllowed}
            <p class="warn">The microphone needs HTTPS (a reverse proxy such as Caddy) or localhost.</p>
          {/if}
        </div>
      </div>
    {/if}
  </section>
{/if}

<style>
  .audio {
    border: 1px solid var(--line);
    background: var(--surface);
    border-radius: var(--radius);
    padding: 8px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
    align-items: center;
  }
  .conn,
  .band,
  .ptt {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  button {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 4px 10px;
    cursor: pointer;
  }
  button:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
  button.small {
    padding: 2px 8px;
    font-size: 12px;
  }
  button.active {
    border-color: var(--warn);
    color: var(--warn);
  }
  .state {
    font-size: 12px;
    color: var(--dim);
  }
  .state.connected {
    color: var(--ok);
  }
  .state.error {
    color: var(--bad);
  }
  .name {
    font-weight: 700;
    font-size: 12px;
    width: 34px;
  }
  .led {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--line);
  }
  .led.on {
    background: var(--ok);
    box-shadow: 0 0 6px var(--ok);
  }
  .meter {
    width: 90px;
    height: 8px;
    background: var(--surface-2);
    border: 1px solid var(--line);
    border-radius: 4px;
    overflow: hidden;
  }
  .fill {
    display: block;
    height: 100%;
    background: var(--accent);
    transition: width 80ms linear;
  }
  .fill.clip {
    background: var(--bad);
  }
  input[type='range'] {
    width: 80px;
  }
  input.pan {
    width: 50px;
  }
  .sat {
    font-size: 12px;
    display: flex;
    gap: 4px;
    align-items: center;
  }
  .pttbtn {
    min-width: 92px;
    font-weight: 700;
    user-select: none;
    touch-action: none;
  }
  .pttbtn.on {
    background: var(--bad);
    border-color: var(--bad);
    color: #fff;
  }
  .pttbtn.keying {
    border-color: var(--warn);
  }
  .why {
    color: var(--bad);
    font-size: 12px;
    max-width: 260px;
  }
  .more {
    margin-left: auto;
  }
  .details {
    display: flex;
    flex-wrap: wrap;
    gap: 24px;
    border-top: 1px solid var(--line);
    padding-top: 8px;
  }
  .col {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 260px;
    font-size: 13px;
  }
  h4 {
    margin: 0;
    font-size: 13px;
  }
  .call {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  .call input {
    text-transform: uppercase;
  }
  .warn {
    color: var(--warn);
    margin: 0;
  }
  .muted {
    color: var(--dim);
    margin: 0;
  }
</style>
