<script lang="ts">
  import type { Snippet } from 'svelte';

  // A native <dialog>: focus trapping, Esc to close and the backdrop come
  // from the browser.
  interface Props {
    title: string;
    open: boolean;
    onclose: () => void;
    children: Snippet;
    footer?: Snippet;
  }
  let { title, open, onclose, children, footer }: Props = $props();
  let el = $state<HTMLDialogElement>();

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      if (typeof el.showModal === 'function') el.showModal();
      else el.setAttribute('open', ''); // jsdom
    }
    if (!open && el.open) {
      if (typeof el.close === 'function') el.close();
      else el.removeAttribute('open');
    }
  });
</script>

<dialog bind:this={el} onclose={onclose} aria-label={title}>
  <header>
    <h3>{title}</h3>
    <button class="x" onclick={onclose} aria-label="Close">×</button>
  </header>
  <div class="content">{@render children()}</div>
  {#if footer}<footer>{@render footer()}</footer>{/if}
</dialog>

<style>
  dialog {
    background: var(--surface);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 0;
    width: min(760px, calc(100% - 24px));
    max-height: calc(100% - 40px);
  }
  dialog::backdrop {
    background: rgba(0, 0, 0, 0.55);
  }
  header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 12px 16px;
    border-bottom: 1px solid var(--line);
  }
  h3 {
    margin: 0;
    font-size: 16px;
  }
  .x {
    background: none;
    border: none;
    font-size: 20px;
    cursor: pointer;
  }
  .content {
    padding: 16px;
    overflow: auto;
  }
  footer {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding: 12px 16px;
    border-top: 1px solid var(--line);
  }
</style>
