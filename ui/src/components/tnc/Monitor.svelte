<script lang="ts">
  // Monitor: every frame heard or sent, colour-coded like Direwolf's console
  // (received MAIN, received SUB, transmitted), with channel filter and a
  // raw / decoded toggle.
  import type { TNCData } from '../../lib/tnc.svelte';
  import type { TNCFrame } from '../../lib/types';

  let { data }: { data: TNCData } = $props();
  let channel = $state<'all' | '0' | '1'>('all');
  let decoded = $state(true);
  let follow = $state(true);
  let box = $state<HTMLDivElement>();

  const frames = $derived(data.frames.filter((f) => channel === 'all' || String(f.channel) === channel));

  $effect(() => {
    void frames.length;
    const b = box;
    if (follow && b) queueMicrotask(() => (b.scrollTop = b.scrollHeight));
  });

  function summary(f: TNCFrame): string {
    const p = f.aprs;
    if (!p) return '';
    const bits: string[] = [p.type];
    if (p.object) bits.push(`"${p.object}"`);
    if (p.position) bits.push(`${p.position.lat.toFixed(4)}, ${p.position.lon.toFixed(4)}`);
    if (p.message) bits.push(`${p.message.kind} → ${p.message.addressee}${p.message.id ? ` #${p.message.id}` : ''}${p.message.text ? `: ${p.message.text}` : ''}`);
    if (p.status) bits.push(p.status);
    if (p.comment) bits.push(p.comment);
    if (p.error) bits.push(`⚠ ${p.error}`);
    return bits.join(' · ');
  }
</script>

<div class="mon" data-testid="tnc-monitor">
  <div class="tools">
    <select bind:value={channel} aria-label="Channel">
      <option value="all">MAIN + SUB</option>
      <option value="0">MAIN (ch 0)</option>
      <option value="1">SUB (ch 1)</option>
    </select>
    <label><input type="checkbox" bind:checked={decoded} /> decoded</label>
    <label><input type="checkbox" bind:checked={follow} /> follow</label>
    <span class="muted">{frames.length} frames</span>
  </div>
  <div class="frames" bind:this={box}>
    {#each frames as f (f.id)}
      <div class="f {f.dir} ch{f.channel}">
        <span class="t">{new Date(f.t).toLocaleTimeString()}</span>
        <span class="ch">{f.dir === 'tx' ? 'TX' : f.channel === 1 ? 'SUB' : 'MAIN'}</span>
        <span class="text">{f.text}</span>
        {#if decoded && (f.aprs || f.error)}<div class="dec">{f.error ?? summary(f)}</div>{/if}
      </div>
    {:else}
      <p class="muted">Nothing heard yet.</p>
    {/each}
  </div>
</div>

<style>
  .mon {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .tools {
    display: flex;
    gap: 12px;
    align-items: center;
    font-size: 13px;
  }
  select {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 3px 6px;
  }
  .frames {
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 6px 8px;
    height: 480px;
    overflow: auto;
    font-family: ui-monospace, monospace;
    font-size: 12px;
  }
  .f {
    padding: 2px 0;
    border-bottom: 1px solid var(--line);
  }
  .t {
    color: var(--dim);
  }
  .ch {
    display: inline-block;
    width: 38px;
    font-weight: 700;
  }
  .ch0 .ch {
    color: var(--ok);
  }
  .ch1 .ch {
    color: #b07cd8;
  }
  .tx .ch,
  .tx .text {
    color: var(--warn);
  }
  .text {
    word-break: break-all;
  }
  .dec {
    color: var(--dim);
    padding-left: 120px;
  }
  .muted {
    color: var(--dim);
  }
</style>
