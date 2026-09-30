<script lang="ts">
  // The main tuning dial: drag around it (or scroll over it) and every 15° is
  // one tuning step, like detents on the IC-910's dial.
  interface Props {
    label: string;
    size?: number;
    ontune: (dir: 1 | -1) => void;
  }
  let { label, size = 150, ontune }: Props = $props();

  let angle = $state(0);
  let last: number | null = null;
  let acc = 0;
  let el = $state<HTMLElement>();

  function pointerAngle(e: PointerEvent): number {
    const r = el!.getBoundingClientRect();
    return (Math.atan2(e.clientY - (r.top + r.height / 2), e.clientX - (r.left + r.width / 2)) * 180) / Math.PI;
  }
  function turn(delta: number) {
    angle += delta;
    acc += delta;
    while (Math.abs(acc) >= 15) {
      ontune(acc > 0 ? 1 : -1);
      acc -= Math.sign(acc) * 15;
    }
  }
  function down(e: PointerEvent) {
    el!.setPointerCapture(e.pointerId);
    last = pointerAngle(e);
  }
  function move(e: PointerEvent) {
    if (last === null) return;
    const a = pointerAngle(e);
    let d = a - last;
    if (d > 180) d -= 360;
    if (d < -180) d += 360;
    last = a;
    turn(d);
  }
  function up() {
    last = null;
  }
  $effect(() => {
    const k = el;
    if (!k) return;
    const w = (e: WheelEvent) => {
      e.preventDefault();
      turn(e.deltaY < 0 ? 15 : -15);
    };
    k.addEventListener('wheel', w, { passive: false });
    return () => k.removeEventListener('wheel', w);
  });
</script>

<div class="dialwrap">
  <div
    bind:this={el}
    class="dial"
    style="width:{size}px;height:{size}px"
    role="slider"
    tabindex="-1"
    aria-label={label}
    aria-valuenow={Math.round(angle)}
    onpointerdown={down}
    onpointermove={move}
    onpointerup={up}
    onpointercancel={up}
  >
    <div class="face" style="transform: rotate({angle}deg)">
      <span class="dimple"></span>
    </div>
  </div>
  <span class="label">{label}</span>
</div>

<style>
  .dialwrap {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
  }
  .dial {
    border-radius: 50%;
    background: var(--chassis-edge);
    padding: 6px;
    cursor: grab;
    touch-action: none;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.45);
  }
  .dial:active {
    cursor: grabbing;
  }
  .face {
    width: 100%;
    height: 100%;
    border-radius: 50%;
    background:
      repeating-conic-gradient(from 0deg, rgba(0, 0, 0, 0.18) 0deg 2deg, transparent 2deg 6deg),
      var(--knob);
    position: relative;
  }
  .dimple {
    position: absolute;
    top: 16%;
    left: 50%;
    width: 22%;
    height: 22%;
    transform: translateX(-50%);
    border-radius: 50%;
    background: radial-gradient(circle at 40% 35%, rgba(0, 0, 0, 0.45), rgba(0, 0, 0, 0.15));
  }
  .label {
    font-size: 10px;
    font-weight: 700;
    letter-spacing: 0.08em;
    color: var(--key-fg);
  }
</style>
