<script lang="ts">
  import type { Radio } from '../../lib/radio.svelte';

  let { radio }: { radio: Radio } = $props();
  let open = $state(false);
</script>

<details class="card log" bind:open>
  <summary>Activity <span class="muted">({radio.log.length})</span></summary>
  <ul>
    {#each radio.log.slice(0, 60) as e, i (i)}
      <li class:err={e.source === 'error'}>
        <span class="t mono">{e.at.toLocaleTimeString()}</span>
        {e.text}
        {#if e.source === 'radio'}<span class="muted">(front panel)</span>{/if}
      </li>
    {:else}
      <li class="muted">Nothing yet.</li>
    {/each}
  </ul>
</details>

<style>
  .log summary {
    cursor: pointer;
    font-weight: 600;
  }
  ul {
    list-style: none;
    padding: 0;
    margin: 8px 0 0;
    max-height: 220px;
    overflow: auto;
    font-size: 13px;
  }
  li {
    padding: 2px 0;
  }
  .t {
    color: var(--dim);
    margin-right: 8px;
  }
  .err {
    color: var(--bad);
  }
</style>
