<script lang="ts">
  // A rotary control like the radio's concentric knobs: drag up/down, scroll,
  // or use the arrow keys. value is 0..1; onchange fires when the operator
  // pauses (so dragging does not flood the radio with commands).
  interface Props {
    label: string;
    value: number;
    disabled?: boolean;
    onchange: (v: number) => void;
  }
  let { label, value, disabled = false, onchange }: Props = $props();

  let local = $state<number | null>(null);
  const shown = $derived(local ?? value);
  const angle = $derived(-135 + shown * 270);
  let timer: ReturnType<typeof setTimeout> | undefined;

  function set(v: number) {
    if (disabled) return;
    local = Math.min(1, Math.max(0, Math.round(v * 255) / 255));
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (local !== null) onchange(local);
      local = null;
    }, 250);
  }

  let dragFrom: { y: number; v: number } | null = null;
  function down(e: PointerEvent) {
    if (disabled) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    dragFrom = { y: e.clientY, v: shown };
  }
  function move(e: PointerEvent) {
    if (dragFrom) set(dragFrom.v + (dragFrom.y - e.clientY) / 150);
  }
  function up() {
    dragFrom = null;
  }
  function key(e: KeyboardEvent) {
    const step = e.shiftKey ? 0.1 : 1 / 255;
    if (e.key === 'ArrowUp' || e.key === 'ArrowRight') set(shown + step);
    else if (e.key === 'ArrowDown' || e.key === 'ArrowLeft') set(shown - step);
    else return;
    e.preventDefault();
    e.stopPropagation();
  }
  let el = $state<HTMLElement>();
  $effect(() => {
    const k = el;
    if (!k) return;
    const w = (e: WheelEvent) => {
      e.preventDefault();
      set(shown + (e.deltaY < 0 ? 4 : -4) / 255);
    };
    k.addEventListener('wheel', w, { passive: false });
    return () => k.removeEventListener('wheel', w);
  });
</script>

<div class="knobwrap" class:disabled>
  <div
    bind:this={el}
    class="knob"
    role="slider"
    tabindex={disabled ? -1 : 0}
    aria-label={label}
    aria-valuemin={0}
    aria-valuemax={100}
    aria-valuenow={Math.round(shown * 100)}
    aria-disabled={disabled}
    onpointerdown={down}
    onpointermove={move}
    onpointerup={up}
    onpointercancel={up}
    onkeydown={key}
  >
    <div class="cap" style="transform: rotate({angle}deg)"><span class="mark"></span></div>
  </div>
  <span class="label">{label}</span>
  <span class="value">{Math.round(shown * 100)}</span>
</div>

<style>
  .knobwrap {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    width: 64px;
  }
  .knobwrap.disabled {
    opacity: 0.45;
  }
  .knob {
    width: 44px;
    height: 44px;
    border-radius: 50%;
    background: var(--chassis-edge);
    padding: 3px;
    cursor: ns-resize;
    touch-action: none;
  }
  .cap {
    width: 100%;
    height: 100%;
    border-radius: 50%;
    background: var(--knob);
    position: relative;
    box-shadow: 0 2px 4px rgba(0, 0, 0, 0.5);
  }
  .mark {
    position: absolute;
    top: 3px;
    left: 50%;
    width: 3px;
    height: 10px;
    margin-left: -1.5px;
    border-radius: 2px;
    background: var(--key-on);
  }
  .label {
    font-size: 10px;
    font-weight: 700;
    letter-spacing: 0.05em;
    color: var(--key-fg);
  }
  .value {
    font-size: 10px;
    color: var(--dim);
  }
</style>
