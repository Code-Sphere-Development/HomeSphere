<script lang="ts">
  import type { Snippet } from 'svelte';
  import { ARC_END, ARC_START, arcPath, fraction, pointToValue, polar, valueToAngle } from './arc';
  import { createSliderState } from './slider-state.svelte';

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

  let box = $state<HTMLDivElement>();

  const inactive = $derived(disabled || value === undefined);
  const sl = createSliderState({
    bounds: () => ({ min, max, step, pageStep }),
    value: () => value,
    inactive: () => inactive,
    oncommit: (v) => oncommit(v),
    box: () => box,
    valueAt
  });
  const shown = $derived(sl.shown);
  const dragging = $derived(sl.dragging);
  const pct = $derived(shown === undefined ? 0 : fraction(shown, min, max) * 100);
  const knob = $derived(polar(C, C, R, valueToAngle(shown ?? min, min, max)));
  const dot = $derived(marker !== undefined && marker >= min && marker <= max ? polar(C, C, R, valueToAngle(marker, min, max)) : null);
  const ends = $derived([polar(C, C, R, ARC_START), polar(C, C, R, ARC_END)]);
  const track = arcPath(C, C, R, ARC_START, ARC_END);
  const nice = (v: number) => String(Number(v.toFixed(2)));

  /** Sets a value from outside (a quick choice): shown at once, sent like a released drag. */
  export function set(v: number) {
    sl.set(v);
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
    onpointerdown={sl.onpointerdown}
    onpointermove={sl.onpointermove}
    onpointerup={sl.onpointerup}
    onpointercancel={sl.onpointercancel}
    onlostpointercapture={sl.onpointercancel}
    onkeydown={sl.onkeydown}
    onblur={sl.flush}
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
