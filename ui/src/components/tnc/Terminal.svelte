<script lang="ts">
  // Connected-mode terminal (BBS, nodes): one session per remote station.
  import type { Radio } from '../../lib/radio.svelte';
  import type { TNCData } from '../../lib/tnc.svelte';

  let { data, radio }: { data: TNCData; radio: Radio } = $props();
  let remote = $state('');
  let via = $state('');
  let input = $state('');
  let current = $state('');
  let box = $state<HTMLDivElement>();

  const sessions = $derived(Object.values(data.sessions));
  const sess = $derived(current ? data.sessions[current] : undefined);

  $effect(() => {
    void sess?.lines?.length;
    const b = box;
    if (b) queueMicrotask(() => (b.scrollTop = b.scrollHeight));
  });

  async function connect(e: SubmitEvent) {
    e.preventDefault();
    const call = remote.trim().toUpperCase();
    if (!call) return;
    const path = via.split(/[,\s]+/).filter(Boolean);
    const r = await radio.run('connect', () => radio.api.tncConnect(call, path));
    if (r) {
      data.sessions[r.remote] = { ...r, lines: data.sessions[r.remote]?.lines ?? r.lines ?? [] };
      current = r.remote;
    }
  }

  async function send(e: SubmitEvent) {
    e.preventDefault();
    if (!current) return;
    const ok = await radio.run('send', () => radio.api.tncSessionSend(current, input));
    if (ok !== undefined) input = '';
  }
</script>

<div class="wrap" data-testid="tnc-terminal">
  <aside>
    <form onsubmit={connect}>
      <input bind:value={remote} placeholder="call (e.g. W1AW-1)" size="11" aria-label="Station" data-testid="term-remote" />
      <input bind:value={via} placeholder="via (optional)" size="11" aria-label="Via" />
      <button type="submit" data-testid="term-connect">Connect</button>
    </form>
    <ul>
      {#each sessions as s (s.remote)}
        <li>
          <button class:sel={s.remote === current} onclick={() => (current = s.remote)}>
            {s.remote} <span class="st {s.state}">{s.state}</span>
          </button>
        </li>
      {:else}
        <li class="muted">No sessions.</li>
      {/each}
    </ul>
  </aside>
  <div class="screen">
    {#if sess}
      <div class="head">
        <strong>{sess.remote}</strong> <span class="st {sess.state}">{sess.state}</span>
        {#if sess.state !== 'disconnected'}
          <button onclick={() => radio.run('disconnect', () => radio.api.tncDisconnect(sess.remote))}>Disconnect</button>
        {:else}
          <button onclick={async () => { await radio.run('close', () => radio.api.tncCloseSession(sess.remote)); delete data.sessions[sess.remote]; current = ''; }}>Close</button>
        {/if}
      </div>
      <div class="lines" bind:this={box} data-testid="term-screen">
        {#each sess.lines ?? [] as l, i (i)}
          <div class="l {l.dir}">{l.dir === 'out' ? '> ' : ''}{l.text}</div>
        {/each}
      </div>
      <form onsubmit={send}>
        <input bind:value={input} class="grow" disabled={sess.state !== 'connected'} aria-label="Send" placeholder="type and press Enter" data-testid="term-input" />
      </form>
    {:else}
      <p class="muted">Connect to a station, or wait for one to connect to you.</p>
    {/if}
  </div>
</div>

<style>
  .wrap {
    display: grid;
    grid-template-columns: 260px 1fr;
    gap: 10px;
  }
  aside form {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  ul {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
  }
  ul button {
    width: 100%;
    text-align: left;
    background: none;
    border: none;
    color: var(--fg);
    padding: 4px 8px;
    border-radius: 4px;
    cursor: pointer;
  }
  ul button.sel {
    background: var(--surface-2);
  }
  input,
  button {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 4px 8px;
  }
  .screen {
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 8px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .head {
    display: flex;
    gap: 10px;
    align-items: center;
  }
  .lines {
    height: 420px;
    overflow: auto;
    font-family: ui-monospace, monospace;
    font-size: 13px;
    white-space: pre-wrap;
  }
  .l.sys {
    color: var(--dim);
    font-style: italic;
  }
  .l.out {
    color: var(--accent);
  }
  form {
    display: flex;
  }
  .grow {
    flex: 1;
  }
  .st {
    font-size: 11px;
    color: var(--dim);
  }
  .st.connected {
    color: var(--ok);
  }
  .st.connecting {
    color: var(--warn);
  }
  .muted {
    color: var(--dim);
    font-size: 13px;
  }
</style>
