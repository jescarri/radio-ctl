<script lang="ts">
  import { formatMHz, freqDigits } from '../../lib/freq';
  import type { BandDisplay } from '../../lib/types';

  interface Props {
    label: 'MAIN' | 'SUB';
    d: BandDisplay;
    selected: boolean;
    sat: boolean;
    /** Keypad buffer while the operator types a frequency on this band. */
    entry?: string | null;
    smeterDb?: number;
    busy?: boolean;
    onselect: () => void;
    /** Mouse wheel over a digit: change the frequency by delta Hz. */
    ontune: (deltaHz: number) => void;
  }
  let { label, d, selected, sat, entry = null, smeterDb, busy = false, onselect, ontune }: Props = $props();

  let digitsEl = $state<HTMLElement>();
  const digits = $derived(freqDigits(d.freq_hz));
  const toneFlag = $derived(d.tsql_on ? 'TSQL' : d.tone_on ? 'T' : '');
  const dup = $derived(d.shift === '+' ? 'DUP+' : d.shift === '-' ? 'DUP-' : '');

  // Wheel tuning needs a non-passive listener to stop the page scrolling.
  $effect(() => {
    const el = digitsEl;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      const place = Number((e.target as HTMLElement).dataset?.place ?? 0);
      if (!place || !d.freq_hz) return;
      e.preventDefault();
      ontune(e.deltaY < 0 ? place : -place);
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  });

  // S-meter: 0..9 then +10..+60 dB, like the radio's bar graph.
  const segments = 15;
  const lit = $derived(
    smeterDb === undefined ? 0 : Math.max(0, Math.min(segments, Math.round(((smeterDb + 54) / 114) * segments))),
  );
</script>

<div
  class="band"
  class:selected
  role="button"
  tabindex="-1"
  aria-label="{label} receiver{selected ? ' (selected)' : ''}"
  data-testid="band-{label}"
  onclick={onselect}
  onkeydown={(e) => e.key === ' ' && onselect()}
>
  <div class="flags">
    <span class="tag">{label}</span>
    {#if selected}<span class="sel">◀</span>{/if}
    <span class="mode seg14">{d.mode || '---'}</span>
    {#if d.narrow}<span class="flag">N</span>{/if}
    {#if dup}<span class="flag">{dup}</span>{/if}
    {#if toneFlag}<span class="flag">{toneFlag}</span>{/if}
    {#if sat}<span class="flag">SAT</span>{/if}
    {#if busy && selected}<span class="flag busy">BUSY</span>{/if}
  </div>

  {#if entry !== null && selected}
    <div class="freq entry" aria-live="polite" data-testid="entry-{label}">
      <span class="seg14">{entry || ' '}</span><span class="cursor">_</span>
    </div>
  {:else}
    <div class="freq" bind:this={digitsEl} data-testid="freq-{label}" role="img" aria-label="{label} {d.freq_hz ? formatMHz(d.freq_hz, 5) + ' MHz' : 'no frequency'}">
      {#each digits as dg, i (i)}
        {#if dg.place === 0}
          <span class="sep">{dg.ch}</span>
        {:else}
          <span class="digit" class:small={dg.place < 1000} data-place={dg.place} title="scroll to tune">
            <span class="ghost" aria-hidden="true">8</span>{dg.ch}
          </span>
        {/if}
      {/each}
    </div>
  {/if}

  {#if selected && smeterDb !== undefined}
    <div class="meter" aria-label="S-meter {smeterDb} dB">
      <span class="scale">S</span>
      {#each Array(segments) as _, i (i)}
        <span class="seg" class:on={i < lit} class:over={i >= 9}></span>
      {/each}
    </div>
  {/if}
</div>

<style>
  .band {
    padding: 6px 10px 8px;
    border-radius: 4px;
    cursor: pointer;
    outline: none;
    border: 1px solid transparent;
  }
  .band.selected {
    border-color: var(--lcd-dim);
  }
  .flags {
    display: flex;
    gap: 10px;
    align-items: center;
    font-size: 12px;
    font-weight: 700;
    letter-spacing: 0.05em;
    min-height: 18px;
  }
  .tag {
    opacity: 0.8;
  }
  .sel {
    font-size: 10px;
  }
  .seg14 {
    font-family: var(--font-seg14);
    font-weight: 700;
  }
  .mode {
    font-size: 15px;
  }
  .flag {
    border: 1px solid currentColor;
    border-radius: 3px;
    padding: 0 4px;
    font-size: 11px;
  }
  .busy {
    background: var(--lcd-fg);
    color: #000;
  }
  :global([data-theme='light']) .busy {
    color: #ffc56b;
  }
  .freq {
    font-family: var(--font-seg);
    font-weight: 700;
    font-size: clamp(34px, 6.5vw, 64px);
    line-height: 1.05;
    text-align: right;
    white-space: nowrap;
    user-select: none;
  }
  .digit {
    position: relative;
    display: inline-block;
  }
  .digit.small {
    font-size: 0.62em;
  }
  .ghost {
    position: absolute;
    inset: 0;
    color: var(--lcd-ghost);
    text-shadow: none;
    pointer-events: none;
  }
  .sep {
    display: inline-block;
    width: 0.3em;
    text-align: center;
  }
  .entry {
    font-family: var(--font-seg14);
  }
  .cursor {
    animation: blink 1s steps(1) infinite;
  }
  @keyframes blink {
    50% {
      opacity: 0;
    }
  }
  .meter {
    display: flex;
    gap: 3px;
    align-items: center;
    margin-top: 4px;
    height: 10px;
  }
  .scale {
    font-size: 10px;
    font-weight: 700;
    width: 12px;
  }
  .seg {
    flex: 1;
    height: 8px;
    background: var(--lcd-ghost);
    border-radius: 1px;
  }
  .seg.on {
    background: var(--lcd-fg);
    box-shadow: var(--lcd-glow);
  }
  .seg.over.on {
    opacity: 0.85;
  }
</style>
