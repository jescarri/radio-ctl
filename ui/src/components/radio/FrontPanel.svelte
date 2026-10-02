<script lang="ts">
  import { onMount } from 'svelte';
  import { BANDS, bandOf, nudge, parseEntry, stepFreq, stepLabel, TUNING_STEPS } from '../../lib/freq';
  import { isEditable, keyAction, SHORTCUTS, type KeyAction } from '../../lib/keyboard';
  import type { Radio } from '../../lib/radio.svelte';
  import { CTCSS_TONES } from '../../lib/tones';
  import BandDisplay from './BandDisplay.svelte';
  import Dial from './Dial.svelte';
  import Key from './Key.svelte';
  import Knob from './Knob.svelte';

  interface Props {
    radio: Radio;
  }
  let { radio }: Props = $props();

  const MODES = ['LSB', 'USB', 'CW', 'FM'];
  const KNOBS: [string, string][] = [
    ['AF', 'AF'], ['SQL', 'SQL'], ['RF', 'RF GAIN'], ['RFPOWER', 'RF PWR'], ['MICGAIN', 'MIC'], ['COMP', 'COMP'], ['NR', 'NR'],
  ];

  let entry = $state<string | null>(null);
  let help = $state(false);
  let step = $state(loadStep());
  let memCh = $state(1);
  let confirmClear = $state(false);

  const s = $derived(radio.state);
  const sel = $derived(radio.band);
  const cur = $derived(radio.display(sel));
  const funcs = $derived(s?.funcs ?? {});
  const levels = $derived(s?.levels ?? {});
  const disabled = $derived(!radio.connected || !s);

  function loadStep(): number {
    try {
      const v = Number(localStorage.getItem('radio-ctl.step'));
      if (TUNING_STEPS.includes(v)) return v;
    } catch {
      /* ignore */
    }
    return 5000;
  }
  function setStep(v: number) {
    step = v;
    try {
      localStorage.setItem('radio-ctl.step', String(v));
    } catch {
      /* ignore */
    }
    // The IC-910 cannot report its step; keep the radio's dial in step too.
    radio.api.setTuningStep(v).catch(() => {});
  }

  // --- radio actions -----------------------------------------------------
  function band(key: 'Main' | 'Sub') {
    return radio.display(key);
  }

  async function setFreq(key: 'Main' | 'Sub', hz: number) {
    const b = radio.state?.bands[key];
    const before = b?.freq_hz;
    if (b) b.freq_hz = hz; // optimistic: the display follows the dial at once
    const ok = await radio.run(`set ${key} frequency`, () => radio.api.setFreq(key, hz));
    if (ok === undefined && b && before !== undefined) {
      b.freq_hz = before;
      radio.refresh('all'); // e.g. the radio exchanged bands or refused
    }
  }
  function tune(key: 'Main' | 'Sub', delta: number) {
    const f = band(key).freq_hz;
    if (f) setFreq(key, nudge(f, delta));
  }
  function stepTune(dir: 1 | -1, fast = false) {
    const f = cur.freq_hz;
    if (!f) return;
    setFreq(sel, fast ? nudge(f, dir * step * 10) : stepFreq(f, step, dir));
  }
  async function select(key: 'Main' | 'Sub') {
    if (key === sel || !s) return;
    const prev = s.band;
    s.band = key;
    if ((await radio.run(`select ${key}`, () => radio.api.setVFO(key))) === undefined) s.band = prev;
  }
  function setMode(mode: string, narrow = cur.narrow) {
    radio.run(`mode ${mode}`, () => radio.api.setMode(sel, mode, narrow));
  }
  function cycleMode() {
    const i = MODES.indexOf(cur.mode);
    setMode(MODES[(i + 1) % MODES.length], false);
  }
  function toggleNarrow() {
    if (cur.mode) setMode(cur.mode, !cur.narrow);
  }
  function func(name: string) {
    radio.run(name, () => radio.api.setFunc(name, !funcs[name]));
  }
  async function cycleDup() {
    const next = cur.shift === '-' ? '+' : cur.shift === '+' ? 'none' : '-';
    const r: { shift: string; offset_hz?: number } = { shift: next };
    if (next !== 'none' && !cur.offset_hz) {
      const sug = await radio.api.suggestRepeater(cur.freq_hz).catch(() => null);
      r.offset_hz = sug?.offset_hz || (cur.freq_hz > 400e6 ? 5_000_000 : 600_000);
    }
    radio.run('duplex', () => radio.api.setRepeater(sel, r));
  }
  function cycleTone() {
    const next = cur.tsql_on ? 'none' : cur.tone_on ? 'tsql' : 'tone';
    const hz = cur.tone_hz || 88.5;
    radio.run('tone', () =>
      radio.api.setRepeater(sel, next === 'tsql' ? { tone_mode: next, tone_hz: hz, tsql_hz: hz } : { tone_mode: next, tone_hz: hz }),
    );
  }
  function setTone(hz: number) {
    const mode = cur.tsql_on ? 'tsql' : cur.tone_on ? 'tone' : 'tone';
    radio.run('tone', () => radio.api.setRepeater(sel, mode === 'tsql' ? { tone_mode: mode, tone_hz: hz, tsql_hz: hz } : { tone_mode: mode, tone_hz: hz }));
  }
  function bandKey(b: (typeof BANDS)[number]) {
    const mem = recallBand(b.name);
    setFreq(sel, mem ?? b.home);
  }
  function nextBand(dir: 1 | -1) {
    const i = BANDS.findIndex((b) => b.name === bandOf(cur.freq_hz)?.name);
    bandKey(BANDS[(i + dir + BANDS.length) % BANDS.length]);
  }
  // Per-band last frequency, like the radio's band stacking.
  function rememberBand(hz: number) {
    const b = bandOf(hz);
    if (!b) return;
    try {
      localStorage.setItem(`radio-ctl.band.${b.name}`, String(hz));
    } catch {
      /* ignore */
    }
  }
  function recallBand(name: string): number | null {
    try {
      const v = Number(localStorage.getItem(`radio-ctl.band.${name}`));
      return v > 0 ? v : null;
    } catch {
      return null;
    }
  }
  $effect(() => {
    if (cur.freq_hz) rememberBand(cur.freq_hz);
  });

  function level(name: string, v: number) {
    radio.run(name, () => radio.api.setLevel(name, v));
  }
  async function preamp() {
    const on = (levels.PREAMP ?? 0) > 0;
    await radio.run('P.AMP', () => radio.api.setLevel('PREAMP', on ? 0 : 20));
  }
  async function att() {
    const on = (levels.ATT ?? 0) > 0;
    await radio.run('ATT', () => radio.api.setLevel('ATT', on ? 0 : 20));
  }
  function agc() {
    radio.run('AGC', () => radio.api.setAGC(s?.agc === 2 ? 'SLOW' : 'FAST'));
  }

  // --- keypad entry ------------------------------------------------------
  function commit() {
    const hz = entry === null ? null : parseEntry(entry);
    if (hz === null) {
      radio.lastError = `"${entry}" is not a frequency in the 2 m, 70 cm or 23 cm band`;
    } else {
      setFreq(sel, hz);
    }
    entry = null;
  }

  function act(a: KeyAction) {
    switch (a.type) {
      case 'digit':
        entry = ((entry ?? '') + a.ch).slice(0, 10);
        break;
      case 'backspace':
        entry = entry ? entry.slice(0, -1) : entry;
        break;
      case 'commit':
        commit();
        break;
      case 'cancel':
        entry = null;
        break;
      case 'tune':
        stepTune(a.dir, a.fast);
        break;
      case 'band':
        nextBand(a.dir);
        break;
      case 'switchBand':
        select(sel === 'Main' ? 'Sub' : 'Main');
        break;
      case 'cycleMode':
        cycleMode();
        break;
      case 'narrow':
        toggleNarrow();
        break;
      case 'sat':
        func('SATMODE');
        break;
      case 'tone':
        cycleTone();
        break;
      case 'dup':
        cycleDup();
        break;
      case 'exchange':
        radio.run('exchange', () => radio.api.vfoOp('XCHG'));
        break;
      case 'help':
        help = !help;
        break;
    }
  }

  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      if (isEditable(e.target) || document.querySelector('dialog[open]')) return;
      if (help && e.key === 'Escape') {
        help = false;
        return;
      }
      const a = keyAction(e, entry !== null);
      if (!a || disabled) return;
      e.preventDefault();
      act(a);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });

  async function memory(op: 'write' | 'recall' | 'clear') {
    const ch = Math.round(memCh);
    if (op === 'write') await radio.run(`write memory ${ch}`, () => radio.api.memWrite(ch));
    if (op === 'recall') {
      await radio.run(`recall memory ${ch}`, () => radio.api.memRecall(ch));
      radio.refresh();
    }
    if (op === 'clear') {
      confirmClear = false;
      await radio.run(`clear memory ${ch}`, () => radio.api.memClear(ch));
    }
  }
</script>

<section class="panel" aria-label="IC-910 front panel">
  <div class="brand">
    <span class="icom">ICOM</span>
    <span class="model">IC-910H <small>VHF/UHF ALL MODE TRANSCEIVER</small></span>
    <span class="spacer"></span>
    {#if radio.readOnly}<span class="pill warn">READ-ONLY</span>{/if}
    <span class="pill" class:bad={s?.transmit_enabled}>{s?.transmit_enabled ? 'TX ENABLED' : 'TX DISABLED'}</span>
    <button class="helpbtn" onclick={() => (help = true)} title="Keyboard shortcuts (?)">⌨ ?</button>
  </div>

  <div class="body">
    <div class="keys left">
      <div class="group">
        {#each MODES as m (m)}
          <Key label={m} legend={m === 'LSB' ? 'mode' : undefined} active={cur.mode === m} {disabled} onclick={() => setMode(m, false)} />
        {/each}
      </div>
      <div class="group">
        <Key label="FIL" legend="narrow" active={cur.narrow} {disabled} onclick={toggleNarrow} title="Narrow filter (N)" />
        <Key label="DUP" legend={cur.shift && cur.shift !== 'None' ? `dup${cur.shift}` : 'simplex'} active={cur.shift === '+' || cur.shift === '-'} {disabled} onclick={cycleDup} title="Duplex (D)" />
        <Key label="TONE" legend={cur.tsql_on ? 'tsql' : cur.tone_on ? 'tone' : 'off'} active={cur.tone_on || cur.tsql_on} {disabled} onclick={cycleTone} title="Tone (T)" />
        <Key label="SAT" legend="satellite" active={!!s?.sat_mode} {disabled} onclick={() => func('SATMODE')} title="Satellite mode (S)" />
      </div>
      <div class="group">
        {#each BANDS as b (b.name)}
          <Key label={b.name} legend={b.name === '2m' ? 'band' : undefined} active={bandOf(cur.freq_hz)?.name === b.name} {disabled} onclick={() => bandKey(b)} />
        {/each}
      </div>
    </div>

    <div class="lcd" data-testid="lcd">
      <div class="indicators">
        {#each [['NB', funcs.NB], ['NR', funcs.NR], ['ANF', funcs.ANF], ['AFC', funcs.AFC], ['COMP', funcs.COMP], ['VOX', funcs.VOX], ['BK', funcs.FBKIN], ['P.AMP', (levels.PREAMP ?? 0) > 0], ['ATT', (levels.ATT ?? 0) > 0], ['SCOPE', funcs.SCOPE], ['RIT', (s?.rit_select ?? 0) > 0], [s?.agc === 3 ? 'AGC-S' : 'AGC-F', s?.agc !== undefined]] as [name, on] (name)}
          <span class="ind" class:on>{name}</span>
        {/each}
        <span class="ts">TS {stepLabel(step)}</span>
      </div>
      <BandDisplay
        label="MAIN"
        d={band('Main')}
        selected={sel === 'Main'}
        sat={!!s?.sat_mode}
        entry={sel === 'Main' ? entry : null}
        smeterDb={s?.smeter_db}
        busy={s?.squelch_open}
        onselect={() => select('Main')}
        ontune={(dh) => tune('Main', dh)}
      />
      <BandDisplay
        label="SUB"
        d={band('Sub')}
        selected={sel === 'Sub'}
        sat={!!s?.sat_mode}
        entry={sel === 'Sub' ? entry : null}
        smeterDb={s?.smeter_db}
        busy={s?.squelch_open}
        onselect={() => select('Sub')}
        ontune={(dh) => tune('Sub', dh)}
      />
      <div class="lcdfoot">
        {#if cur.shift && cur.shift !== 'None' && cur.offset_hz}<span>OFFSET {(cur.offset_hz / 1e6).toFixed(3)}</span>{/if}
        {#if cur.tsql_on && cur.tsql_hz}<span>TSQL {cur.tsql_hz.toFixed(1)}</span>{:else if cur.tone_on && cur.tone_hz}<span>TONE {cur.tone_hz.toFixed(1)}</span>{/if}
        {#if s?.mem_channel}<span>M-CH {s.mem_channel}</span>{/if}
        {#if s?.split}<span>SPLIT</span>{/if}
      </div>
    </div>

    <div class="keys right">
      <div class="group">
        <Key label="M/S" legend="main/sub" {disabled} onclick={() => select(sel === 'Main' ? 'Sub' : 'Main')} title="Switch MAIN/SUB (Tab)" />
        <Key label="EXCH" legend="bands" {disabled} onclick={() => radio.run('exchange', () => radio.api.vfoOp('XCHG'))} title="Exchange MAIN and SUB (X)" />
        <Key label="A=B" legend="vfo" {disabled} onclick={() => radio.run('A=B', () => radio.api.vfoOp('CPY'))} />
      </div>
      <div class="group">
        <Key label="NB" active={!!funcs.NB} {disabled} onclick={() => func('NB')} />
        <Key label="NR" active={!!funcs.NR} {disabled} onclick={() => func('NR')} />
        <Key label="ANF" active={!!funcs.ANF} {disabled} onclick={() => func('ANF')} />
        <Key label="AFC" active={!!funcs.AFC} {disabled} onclick={() => func('AFC')} />
      </div>
      <div class="group">
        <Key label="P.AMP" active={(levels.PREAMP ?? 0) > 0} {disabled} onclick={preamp} />
        <Key label="ATT" active={(levels.ATT ?? 0) > 0} {disabled} onclick={att} />
        <Key label="AGC" legend={s?.agc === 3 ? 'slow' : 'fast'} active={s?.agc === 3} {disabled} onclick={agc} />
        <Key label="COMP" active={!!funcs.COMP} {disabled} onclick={() => func('COMP')} />
      </div>
    </div>

    <div class="dials">
      <Dial label="MAIN DIAL" size={150} ontune={(d) => stepTune(d)} />
      <Dial label="SUB DIAL" size={76} ontune={(d) => tune(sel === 'Main' ? 'Sub' : 'Main', d * step)} />
    </div>
  </div>

  <div class="strip">
    <div class="knobs">
      {#each KNOBS as [name, label] (name)}
        <Knob {label} value={levels[name] ?? 0} {disabled} onchange={(v) => level(name, v)} />
      {/each}
    </div>
    <div class="side">
      <label class="field"
        >Tuning step
        <select value={step} onchange={(e) => setStep(Number(e.currentTarget.value))}>
          {#each TUNING_STEPS as t (t)}<option value={t}>{stepLabel(t)}</option>{/each}
        </select>
      </label>
      <label class="field"
        >CTCSS tone
        <select value={cur.tone_hz ?? 88.5} onchange={(e) => setTone(Number(e.currentTarget.value))} {disabled}>
          {#each CTCSS_TONES as t (t)}<option value={t}>{t.toFixed(1)} Hz</option>{/each}
        </select>
      </label>
      <div class="mem">
        <label class="field">Memory <input type="number" min="1" max="106" bind:value={memCh} /></label>
        <button class="btn" {disabled} onclick={() => memory('write')} title="Store the VFO in this channel">MW</button>
        <button class="btn" {disabled} onclick={() => memory('recall')} title="Copy the channel to the VFO">M▸VFO</button>
        {#if confirmClear}
          <button class="btn danger" onclick={() => memory('clear')}>Erase {memCh}?</button>
          <button class="btn" onclick={() => (confirmClear = false)}>Keep</button>
        {:else}
          <button class="btn" {disabled} onclick={() => (confirmClear = true)}>MCL</button>
        {/if}
      </div>
    </div>
  </div>

  {#if radio.lastError}
    <div class="error" role="alert">
      {radio.lastError}
      <button class="x" onclick={() => (radio.lastError = null)} aria-label="dismiss">×</button>
    </div>
  {/if}
</section>

{#if help}
  <div class="overlay" role="presentation" onclick={() => (help = false)}>
    <div class="helpbox card" role="dialog" aria-label="Keyboard shortcuts" tabindex="-1" onclick={(e) => e.stopPropagation()} onkeydown={() => {}}>
      <h3>Keyboard</h3>
      <table class="list">
        <tbody>
          {#each SHORTCUTS as [k, what] (k)}<tr><td class="mono">{k}</td><td>{what}</td></tr>{/each}
        </tbody>
      </table>
      <p class="muted">Scroll over any digit to tune it; drag or scroll the dials. Keys act on the selected receiver (◀).</p>
      <button class="btn" onclick={() => (help = false)}>Close</button>
    </div>
  </div>
{/if}

<style>
  .panel {
    background: var(--chassis);
    border: 1px solid var(--chassis-edge);
    border-radius: 12px;
    padding: 12px 16px 16px;
    box-shadow: 0 10px 30px rgba(0, 0, 0, 0.35), inset 0 1px 0 rgba(255, 255, 255, 0.06);
    color: var(--key-fg);
  }
  .brand {
    display: flex;
    align-items: baseline;
    gap: 12px;
    margin-bottom: 10px;
    flex-wrap: wrap;
  }
  .icom {
    font-weight: 900;
    font-style: italic;
    letter-spacing: 0.08em;
    font-size: 18px;
  }
  .model {
    font-weight: 700;
    letter-spacing: 0.06em;
  }
  .model small {
    font-size: 9px;
    color: var(--dim);
    margin-left: 6px;
  }
  .spacer {
    flex: 1;
  }
  .pill {
    font-size: 11px;
    font-weight: 700;
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 1px 8px;
    color: var(--dim);
  }
  .pill.warn {
    color: var(--warn);
    border-color: var(--warn);
  }
  .pill.bad {
    color: var(--bad);
    border-color: var(--bad);
  }
  .helpbtn {
    background: none;
    border: 1px solid var(--line);
    border-radius: 6px;
    color: var(--key-fg);
    cursor: pointer;
    padding: 2px 8px;
  }
  .body {
    display: grid;
    grid-template-columns: auto minmax(360px, 1fr) auto auto;
    gap: 14px;
    align-items: center;
  }
  .keys {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .group {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: 6px;
  }
  .lcd {
    background: var(--lcd-bg);
    color: var(--lcd-fg);
    text-shadow: var(--lcd-glow);
    border: 3px solid var(--lcd-border);
    border-radius: 8px;
    padding: 8px 6px;
    box-shadow: inset 0 2px 10px rgba(0, 0, 0, 0.55);
    min-width: 0;
  }
  .indicators {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 10px;
    font-size: 10px;
    font-weight: 700;
    padding: 0 10px 4px;
  }
  .ind {
    color: var(--lcd-ghost);
    text-shadow: none;
  }
  .ind.on {
    color: var(--lcd-fg);
    text-shadow: var(--lcd-glow);
  }
  .ts {
    margin-left: auto;
  }
  .lcdfoot {
    display: flex;
    gap: 14px;
    font-size: 11px;
    font-weight: 700;
    padding: 2px 10px 0;
    min-height: 16px;
  }
  .dials {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
  }
  .strip {
    display: flex;
    justify-content: space-between;
    gap: 16px;
    margin-top: 14px;
    flex-wrap: wrap;
    align-items: flex-end;
  }
  .knobs {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .side {
    display: flex;
    gap: 10px;
    align-items: flex-end;
    flex-wrap: wrap;
  }
  .side .field {
    color: var(--key-fg);
  }
  .mem {
    display: flex;
    gap: 6px;
    align-items: flex-end;
  }
  .mem input {
    width: 70px;
  }
  .error {
    margin-top: 10px;
    background: color-mix(in srgb, var(--bad) 18%, transparent);
    border: 1px solid var(--bad);
    color: var(--fg);
    border-radius: 6px;
    padding: 6px 10px;
    display: flex;
    justify-content: space-between;
  }
  .x {
    background: none;
    border: none;
    color: inherit;
    cursor: pointer;
    font-size: 16px;
  }
  .overlay {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.5);
    display: grid;
    place-items: center;
    z-index: 20;
  }
  .helpbox {
    max-width: 520px;
    width: calc(100% - 32px);
  }
  @media (max-width: 1100px) {
    .body {
      grid-template-columns: 1fr;
    }
    .keys {
      flex-direction: row;
      flex-wrap: wrap;
    }
    .group {
      grid-template-columns: repeat(4, auto);
    }
    .dials {
      flex-direction: row;
      justify-content: center;
    }
    .lcd {
      order: -1;
    }
  }
</style>
