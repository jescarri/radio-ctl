<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    label: string;
    /** Secondary legend printed above the key (like the radio's). */
    legend?: string;
    active?: boolean;
    disabled?: boolean;
    title?: string;
    wide?: boolean;
    onclick: () => void;
    children?: Snippet;
  }
  let { label, legend, active = false, disabled = false, title, wide = false, onclick, children }: Props = $props();
</script>

<div class="keywrap" class:wide>
  {#if legend}<span class="legend">{legend}</span>{/if}
  <button type="button" class="key" class:active {disabled} {title} aria-pressed={active} {onclick}>
    <span class="led" class:on={active}></span>
    {#if children}{@render children()}{:else}{label}{/if}
  </button>
</div>

<style>
  .keywrap {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 2px;
    min-width: 58px;
  }
  .keywrap.wide {
    min-width: 88px;
  }
  .legend {
    font-size: 9px;
    text-align: center;
    color: var(--dim);
    letter-spacing: 0.06em;
    text-transform: uppercase;
  }
  .key {
    position: relative;
    background: var(--key);
    color: var(--key-fg);
    border: 1px solid var(--chassis-edge);
    border-radius: 4px;
    padding: 7px 8px 6px;
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.04em;
    cursor: pointer;
    box-shadow: 0 2px 0 var(--chassis-edge), inset 0 1px 0 rgba(255, 255, 255, 0.08);
    transition: transform 0.05s;
  }
  .key:active:not(:disabled) {
    transform: translateY(1px);
    box-shadow: 0 1px 0 var(--chassis-edge);
  }
  .led {
    position: absolute;
    top: 3px;
    right: 3px;
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: rgba(0, 0, 0, 0.25);
  }
  .led.on {
    background: var(--key-on);
    box-shadow: 0 0 5px var(--key-on);
  }
</style>
