<script lang="ts">
  // APRS messages: one thread per callsign (bulletins per BLN address), with
  // delivery state for what we sent (queued → sent ×n → acked / rejected /
  // failed).
  import type { Radio } from '../../lib/radio.svelte';
  import type { TNCData } from '../../lib/tnc.svelte';

  let { data, radio }: { data: TNCData; radio: Radio } = $props();
  let peer = $state('');
  let to = $state('');
  let text = $state('');
  let error = $state('');

  const threads = $derived(data.threads());
  const peers = $derived([...threads.keys()].sort((a, b) => {
    const la = threads.get(a)!.at(-1)!.t, lb = threads.get(b)!.at(-1)!.t;
    return Date.parse(lb) - Date.parse(la);
  }));
  const thread = $derived(threads.get(peer) ?? []);

  $effect(() => {
    if (!peer && peers.length) peer = peers[0];
  });

  async function send(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    const dest = (to || peer).trim().toUpperCase();
    if (!dest || !text.trim()) return;
    try {
      await radio.api.aprsSend(dest, text.trim());
      text = '';
      peer = dest;
      to = '';
    } catch (err) {
      error = (err as Error).message;
    }
  }

  const stateLabel = (s: string, tries: number) => (s === 'sent' ? `sent ×${tries}` : s);
</script>

<div class="wrap" data-testid="aprs-messages">
  <ul class="peers">
    {#each peers as p (p)}
      <li><button class:sel={p === peer} onclick={() => (peer = p)}>{p} <span class="muted">{threads.get(p)?.length}</span></button></li>
    {:else}
      <li class="muted">No messages yet.</li>
    {/each}
  </ul>
  <div class="conv">
    <div class="lines">
      {#each thread as m (m.id)}
        <div class="msg {m.direction}">
          <span class="t">{new Date(m.t).toLocaleTimeString()}</span>
          <span class="from">{m.direction === 'out' ? 'me' : m.src}</span>
          <span class="text">{m.text}</span>
          {#if m.direction === 'out'}
            <span class="st {m.state}" title={m.reason}>{stateLabel(m.state, m.tries)}{m.reason ? ` — ${m.reason}` : ''}</span>
            {#if m.state === 'queued' || m.state === 'sent'}
              <button class="x" onclick={() => radio.run('cancel message', () => radio.api.aprsCancel(m.id))} title="Give up">✕</button>
            {/if}
          {/if}
        </div>
      {/each}
    </div>
    <form onsubmit={send}>
      <input bind:value={to} placeholder={peer || 'to callsign'} size="10" aria-label="To" data-testid="msg-to" />
      <input bind:value={text} maxlength="67" placeholder="message (67 characters)" class="grow" aria-label="Message" data-testid="msg-text" />
      <button type="submit" data-testid="msg-send">Send</button>
    </form>
    {#if error}<p class="err" data-testid="msg-error">{error}</p>{/if}
    {#if !data.callsign}<p class="muted">Set the station callsign (audio bar ▾) to send messages.</p>{/if}
  </div>
</div>

<style>
  .wrap {
    display: grid;
    grid-template-columns: 200px 1fr;
    gap: 10px;
    min-height: 420px;
  }
  .peers {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .peers button {
    width: 100%;
    text-align: left;
    background: none;
    border: none;
    color: var(--fg);
    padding: 4px 8px;
    border-radius: 4px;
    cursor: pointer;
  }
  .peers button.sel,
  .peers button:hover {
    background: var(--surface-2);
  }
  .conv {
    display: flex;
    flex-direction: column;
    gap: 8px;
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 8px;
  }
  .lines {
    flex: 1;
    overflow: auto;
    max-height: 420px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .msg {
    display: flex;
    gap: 8px;
    font-size: 13px;
    align-items: baseline;
  }
  .msg.out .from {
    color: var(--accent);
  }
  .t {
    color: var(--dim);
    font-size: 11px;
  }
  .from {
    font-weight: 600;
  }
  .text {
    flex: 1;
  }
  .st {
    font-size: 11px;
    color: var(--dim);
  }
  .st.acked {
    color: var(--ok);
  }
  .st.failed,
  .st.rejected {
    color: var(--bad);
  }
  form {
    display: flex;
    gap: 6px;
  }
  input,
  button {
    background: var(--surface-2);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 4px 8px;
  }
  .grow {
    flex: 1;
  }
  .x {
    padding: 0 6px;
    font-size: 11px;
  }
  .muted {
    color: var(--dim);
    font-size: 12px;
  }
  .err {
    color: var(--bad);
    margin: 0;
    font-size: 13px;
  }
</style>
