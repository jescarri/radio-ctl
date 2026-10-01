<script lang="ts">
  import { clock } from '../../lib/geo';
  import type { Pass } from '../../lib/types';

  // Pass prediction controls: step or play the predicted pass backwards and
  // forwards, as Orbitron's time controls do. The page shows the satellite at
  // time `t` while this bar is open; "Live" returns to real time.
  interface Props {
    name: string;
    pass: Pass;
    /** Replay window (ms) — a little before AOS to a little after LOS. */
    from: number;
    to: number;
    t: number;
    /** 0 paused, else the playback rate (negative plays backwards). */
    rate: number;
    speed: number;
    onseek: (t: number) => void;
    onrate: (rate: number) => void;
    onspeed: (speed: number) => void;
    onclose: () => void;
  }
  let { name, pass, from, to, t, rate, speed, onseek, onrate, onspeed, onclose }: Props = $props();

  const aos = $derived(Date.parse(pass.aos));
  const los = $derived(Date.parse(pass.los));
  const pct = (x: number) => ((x - from) / (to - from)) * 100;
  const fmt = new Intl.DateTimeFormat(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' });
  const rel = $derived(
    t < aos ? `AOS in ${clock((aos - t) / 1000)}` : t <= los ? `AOS +${clock((t - aos) / 1000)} · LOS in ${clock((los - t) / 1000)}` : `LOS +${clock((t - los) / 1000)}`,
  );
  const seek = (x: number) => onseek(Math.max(from, Math.min(to, x)));
  const play = (dir: 1 | -1) => onrate(rate && Math.sign(rate) === dir ? 0 : dir * speed);

  function onKey(e: KeyboardEvent) {
    const step = e.shiftKey ? 60_000 : 10_000;
    if (e.key === 'ArrowLeft') seek(t - step);
    else if (e.key === 'ArrowRight') seek(t + step);
    else if (e.key === ' ') onrate(rate ? 0 : speed);
    else if (e.key === 'Escape') onclose();
    else return;
    e.preventDefault();
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="replay" role="group" aria-label="Pass prediction for {name}" tabindex="-1" onkeydown={onKey} data-testid="pass-replay">
  <div class="row">
    <span class="tag">PREDICTION</span>
    <strong>{name}</strong>
    <span class="time mono" data-testid="replay-time">{fmt.format(new Date(t))}</span>
    <span class="muted small mono">{rel}</span>
    <span class="spacer"></span>
    <button class="btn" onclick={onclose} data-testid="replay-close" title="Back to real time (Esc)">✕ Live</button>
  </div>
  <div class="row">
    <div class="buttons">
      <button class="btn" onclick={() => seek(aos)} title="Jump to AOS" aria-label="Jump to AOS">⏮</button>
      <button class="btn" onclick={() => seek(t - 60_000)} title="Back 1 minute (Shift+←)" aria-label="Back 1 minute">−1m</button>
      <button class="btn" onclick={() => seek(t - 10_000)} title="Back 10 seconds (←)" aria-label="Back 10 seconds">−10s</button>
      <button class="btn" class:on={rate < 0} onclick={() => play(-1)} title="Play backwards"
        aria-label={rate < 0 ? 'Pause' : 'Play backwards'} data-testid="replay-back">{rate < 0 ? '⏸' : '◀'}</button>
      <button class="btn" class:on={rate > 0} onclick={() => play(1)} title="Play forwards (Space)"
        aria-label={rate > 0 ? 'Pause' : 'Play forwards'} data-testid="replay-play">{rate > 0 ? '⏸' : '▶'}</button>
      <button class="btn" onclick={() => seek(t + 10_000)} title="Forward 10 seconds (→)" aria-label="Forward 10 seconds" data-testid="replay-step">+10s</button>
      <button class="btn" onclick={() => seek(t + 60_000)} title="Forward 1 minute (Shift+→)" aria-label="Forward 1 minute">+1m</button>
      <button class="btn" onclick={() => seek(los)} title="Jump to LOS" aria-label="Jump to LOS">⏭</button>
      <label class="speed">speed
        <select value={String(speed)} onchange={(e) => onspeed(Number((e.currentTarget as HTMLSelectElement).value))}>
          {#each [1, 5, 10, 30, 60] as s (s)}<option value={String(s)}>{s}×</option>{/each}
        </select>
      </label>
    </div>
    <div class="slider">
      <input type="range" min={from} max={to} step="1000" value={t} aria-label="Prediction time"
        oninput={(e) => seek(Number((e.currentTarget as HTMLInputElement).value))} data-testid="replay-slider" />
      <div class="pass" style="left: {pct(aos)}%; width: {pct(los) - pct(aos)}%" title="Above the horizon"></div>
    </div>
  </div>
</div>

<style>
  .replay {
    grid-column: 1 / -1;
    display: flex;
    flex-direction: column;
    gap: 6px;
    border: 1px solid var(--accent);
    border-radius: 8px;
    background: var(--surface);
    padding: 8px 12px;
    outline: none;
  }
  .row {
    display: flex;
    gap: 10px;
    align-items: center;
    flex-wrap: wrap;
  }
  .tag {
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.06em;
    color: var(--accent);
    border: 1px solid currentColor;
    border-radius: 3px;
    padding: 0 5px;
  }
  .time {
    font-weight: 600;
  }
  .mono {
    font-variant-numeric: tabular-nums;
  }
  .small {
    font-size: 12px;
  }
  .spacer {
    flex: 1;
  }
  .buttons {
    display: flex;
    gap: 4px;
    align-items: center;
  }
  .buttons .btn {
    min-width: 34px;
    padding-inline: 6px;
  }
  .btn.on {
    border-color: var(--accent);
    color: var(--accent);
  }
  .speed {
    display: flex;
    gap: 4px;
    align-items: center;
    font-size: 12px;
    margin-left: 6px;
  }
  .slider {
    position: relative;
    flex: 1;
    min-width: 200px;
    display: flex;
    align-items: center;
  }
  .slider input {
    width: 100%;
    position: relative;
    z-index: 1;
  }
  .pass {
    position: absolute;
    top: 50%;
    height: 8px;
    transform: translateY(-50%);
    background: color-mix(in srgb, var(--ok) 35%, transparent);
    border-radius: 3px;
    pointer-events: none;
    z-index: 2;
  }
</style>
