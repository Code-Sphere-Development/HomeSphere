<script lang="ts">
  import { onDestroy, untrack, type Snippet } from 'svelte';
  import { ARC_END, ARC_START, arcPath, fraction, pointToValue, polar, snap, valueToAngle } from './arc';

  /**
   * A dial in the shape of a 270° arc (gap at the bottom): drag the knob or tap the
   * arc. While dragging only the display follows; oncommit runs once on release.
   * Keyboard (role slider): arrows = one step, Page up/down = pageStep, Home/End =
   * min/max; sent after a short pause or when the focus leaves, never once per key repeat.
   * oncommit may return a promise of how the command ended ('sent', else the dial springs back).
   */
  let {
    min,
    max,
    step,
    pageStep,
    value,
    disabled = false,
    label,
    format,
    marker,
    oncommit,
    children
  }: {
    min: number;
    max: number;
    step: number;
    /** Size of Page up/down; default ten steps. */
    pageStep?: number;
    /** The reported value; undefined: empty arc, nothing to operate. */
    value: number | undefined;
    disabled?: boolean;
    /** Accessible name. */
    label: string;
    /** Text of a value (aria-valuetext). */
    format: (v: number) => string;
    /** A second, read-only value (the room temperature) shown as a dot on the arc. */
    marker?: number;
    oncommit: (v: number) => unknown;
    /** The middle of the dial; gets the value shown (also while dragging). */
    children?: Snippet<[number | undefined]>;
  } = $props();

  const W = 260;
  const H = 240;
  const C = 130;
  const R = 100;
  const KEY_DELAY = 600; // ms of quiet after the last key press before the command goes out
  const HOLD_MAX = 10000; // ms a sent value is kept when the device does not report anything new

  let box = $state<HTMLDivElement>();
  // Value under the finger / typed with the keys, not sent yet.
  let preview = $state<number | null>(null);
  // Value sent and not yet confirmed by a report.
  let held = $state<number | null>(null);
  let dragging = $state(false);
  let pointerId: number | null = null;
  let keyTimer: ReturnType<typeof setTimeout> | null = null;
  let holdTimer: ReturnType<typeof setTimeout> | null = null;

  const inactive = $derived(disabled || value === undefined);
  const shown = $derived(preview ?? held ?? value);
  const pct = $derived(shown === undefined ? 0 : fraction(shown, min, max) * 100);
  const knob = $derived(polar(C, C, R, valueToAngle(shown ?? min, min, max)));
  const dot = $derived(marker !== undefined && marker >= min && marker <= max ? polar(C, C, R, valueToAngle(marker, min, max)) : null);
  const ends = $derived([polar(C, C, R, ARC_START), polar(C, C, R, ARC_END)]);
  const track = arcPath(C, C, R, ARC_START, ARC_END);
  const nice = (v: number) => String(Number(v.toFixed(2)));

  // A newer report ends the wait for the sent value.
  $effect(() => {
    void value;
    untrack(() => release());
  });
  // Operation ends (offline, read-only): drop anything half done.
  $effect(() => {
    if (inactive) untrack(() => cancel());
  });
  onDestroy(() => {
    clearKey();
    clearHold();
  });

  function clearKey() {
    if (keyTimer !== null) clearTimeout(keyTimer);
    keyTimer = null;
  }
  function clearHold() {
    if (holdTimer !== null) clearTimeout(holdTimer);
    holdTimer = null;
  }
  function release() {
    clearHold();
    held = null;
  }
  function cancel() {
    clearKey();
    preview = null;
    dragging = false;
    pointerId = null;
  }

  function commit(v: number) {
    clearKey();
    preview = null;
    if (v === value) return;
    held = v;
    clearHold();
    holdTimer = setTimeout(release, HOLD_MAX);
    void Promise.resolve(oncommit(v)).then((outcome) => {
      // Refused, cancelled (PIN) or failed: back to what the device reports.
      if (outcome !== undefined && outcome !== 'sent' && held === v) release();
    });
  }

  /** Sets a value from outside (a quick choice): shown at once, sent like a released drag. */
  export function set(v: number) {
    if (inactive) return;
    cancel();
    commit(snap(v, min, max, step));
  }

  function valueAt(e: PointerEvent): number | null {
    const r = box?.getBoundingClientRect();
    if (!r || r.width === 0 || r.height === 0) return null;
    const dx = ((e.clientX - r.left) * W) / r.width - C;
    const dy = ((e.clientY - r.top) * H) / r.height - C;
    // The middle (text) is no target: only the ring around the arc.
    if (Math.hypot(dx, dy) < R * 0.5) return null;
    return pointToValue(dx, dy, min, max, step);
  }

  function onpointerdown(e: PointerEvent) {
    if (inactive || e.button > 0 || dragging) return;
    const v = valueAt(e);
    if (v === null) return;
    e.preventDefault();
    clearKey();
    box?.focus({ preventScroll: true });
    try {
      box?.setPointerCapture?.(e.pointerId);
    } catch {
      /* no capture: moves outside are lost, release still ends it */
    }
    pointerId = e.pointerId;
    dragging = true;
    preview = v;
  }
  function onpointermove(e: PointerEvent) {
    if (!dragging || e.pointerId !== pointerId) return;
    const v = valueAt(e);
    if (v !== null) preview = v;
  }
  function onpointerup(e: PointerEvent) {
    if (!dragging || e.pointerId !== pointerId) return;
    const v = valueAt(e) ?? preview;
    dragging = false;
    pointerId = null;
    if (v !== null) commit(v);
  }
  function onpointercancel(e: PointerEvent) {
    if (!dragging || e.pointerId !== pointerId) return;
    cancel();
  }

  function onkeydown(e: KeyboardEvent) {
    if (dragging) {
      if (e.key === 'Escape') {
        // Only ends the drag; the dialog around stays open.
        e.preventDefault();
        e.stopPropagation();
        try {
          if (pointerId !== null) box?.releasePointerCapture?.(pointerId);
        } catch {
          /* already released */
        }
        cancel();
      }
      return;
    }
    if (inactive || e.altKey || e.ctrlKey || e.metaKey) return;
    const page = pageStep ?? step * 10;
    const base = shown ?? min;
    let next: number;
    switch (e.key) {
      case 'ArrowLeft':
      case 'ArrowDown':
        next = base - step;
        break;
      case 'ArrowRight':
      case 'ArrowUp':
        next = base + step;
        break;
      case 'PageDown':
        next = base - page;
        break;
      case 'PageUp':
        next = base + page;
        break;
      case 'Home':
        next = min;
        break;
      case 'End':
        next = max;
        break;
      default:
        return;
    }
    e.preventDefault();
    preview = snap(next, min, max, step);
    clearKey();
    keyTimer = setTimeout(flush, KEY_DELAY);
  }
  function flush() {
    clearKey();
    if (preview !== null && !dragging) commit(preview);
  }
</script>

<div class="dial" class:inactive>
  <div
    bind:this={box}
    class="slider"
    class:dragging
    role="slider"
    tabindex={inactive ? -1 : 0}
    aria-label={label}
    aria-orientation="horizontal"
    aria-valuemin={min}
    aria-valuemax={max}
    aria-valuenow={shown}
    aria-valuetext={shown === undefined ? undefined : format(shown)}
    aria-disabled={inactive}
    {onpointerdown}
    {onpointermove}
    {onpointerup}
    {onpointercancel}
    onlostpointercapture={onpointercancel}
    {onkeydown}
    onblur={flush}
  >
    <svg viewBox="0 0 {W} {H}" aria-hidden="true" focusable="false">
      <path class="track" d={track} />
      {#if shown !== undefined && pct > 0}
        <path class="fill" d={track} pathLength="100" stroke-dasharray="{pct} 100" />
      {/if}
      {#if dot}<circle class="room" cx={dot[0]} cy={dot[1]} r="4.5" />{/if}
      {#if shown !== undefined}
        <circle class="focus" cx={knob[0]} cy={knob[1]} r="20" />
        <circle class="knob" cx={knob[0]} cy={knob[1]} r="13" />
      {/if}
      <text class="end" x={ends[0][0] - 4} y={ends[0][1] + 26} text-anchor="middle">{nice(min)}°</text>
      <text class="end" x={ends[1][0] + 4} y={ends[1][1] + 26} text-anchor="middle">{nice(max)}°</text>
    </svg>
  </div>
  <div class="middle" aria-live="polite">{@render children?.(shown)}</div>
</div>

<style>
  .dial {
    position: relative;
    width: min(100%, 260px);
    aspect-ratio: 260 / 240;
    margin-inline: auto;
  }
  .slider {
    width: 100%;
    height: 100%;
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    -webkit-tap-highlight-color: transparent;
    cursor: pointer;
    outline: none;
    border-radius: var(--radius-m);
  }
  .inactive .slider {
    cursor: default;
  }
  svg {
    display: block;
    width: 100%;
    height: 100%;
    overflow: visible;
  }
  .track,
  .fill {
    fill: none;
    stroke-width: 16;
    stroke-linecap: round;
  }
  .track {
    stroke: var(--color-surface-sunken);
  }
  .fill {
    stroke: var(--color-on);
  }
  .knob {
    fill: var(--color-surface-raised);
    stroke: var(--color-on);
    stroke-width: 4;
  }
  .slider.dragging .knob {
    stroke-width: 6;
  }
  .room {
    fill: var(--color-text);
    stroke: var(--color-surface-raised);
    stroke-width: 2;
  }
  .focus {
    fill: none;
    stroke: var(--color-focus);
    stroke-width: 2.5;
    opacity: 0;
  }
  .slider:focus-visible .focus {
    opacity: 1;
  }
  .end {
    fill: var(--color-text-muted);
    font-size: 13px;
  }
  .inactive svg {
    opacity: 0.5;
  }
  .middle {
    position: absolute;
    left: 50%;
    top: 54.17%;
    transform: translate(-50%, -50%);
    width: 62%;
    display: grid;
    justify-items: center;
    text-align: center;
    pointer-events: none;
  }
</style>
