<script lang="ts">
  import { fraction, snap } from './arc';
  import { createSliderState } from './slider-state.svelte';

  /**
   * A vertical bar that is a slider: the fill shows the real value (`fill`), the marker the value
   * that is set (`value`, the target); drag or tap the bar to choose a new one. While dragging only
   * the marker and its text follow; `oncommit` runs once on release. Keyboard (role slider): arrows =
   * one step, Page up/down = pageStep, Home/End = min/max, sent after a short pause or when the
   * focus leaves, never once per key repeat. `oncommit` may return a promise of how the command
   * ended ('sent', else the marker springs back). `readonly`: only a display.
   */
  let {
    min,
    max,
    step,
    pageStep,
    value,
    fill,
    disabled = false,
    readonly = false,
    label,
    format,
    oncommit
  }: {
    min: number;
    max: number;
    step: number;
    /** Size of Page up/down; default ten steps. */
    pageStep?: number;
    /** The value that is set (the target height); without one the fill is used. */
    value?: number;
    /** The real value the bar is filled up to (the current height). */
    fill?: number;
    disabled?: boolean;
    /** Only shows the values: no operation. */
    readonly?: boolean;
    /** Accessible name. */
    label: string;
    /** Text of a value (aria-valuetext and the bubble while choosing). */
    format: (v: number) => string;
    oncommit?: (v: number) => unknown;
  } = $props();

  let box = $state<HTMLDivElement>();

  const base = $derived(value ?? fill);
  const inactive = $derived(disabled || readonly || base === undefined || !oncommit);
  const sl = createSliderState({
    bounds: () => ({ min, max, step, pageStep }),
    value: () => base,
    inactive: () => inactive,
    oncommit: (v) => oncommit?.(v),
    box: () => box,
    valueAt
  });
  const shown = $derived(sl.shown);
  const changing = $derived(sl.preview !== null || (sl.shown !== undefined && sl.shown !== base));
  const fillPct = $derived(fill === undefined ? 0 : fraction(fill, min, max) * 100);
  const markPct = $derived(shown === undefined ? 0 : fraction(shown, min, max) * 100);

  /** Sets a value from outside (a position key): shown at once, sent like a released drag. */
  export function set(v: number) {
    sl.set(v);
  }

  function valueAt(e: PointerEvent): number | null {
    const r = box?.getBoundingClientRect();
    if (!r || r.height === 0) return null;
    // Bottom is min, top is max.
    const f = 1 - (e.clientY - r.top) / r.height;
    return snap(min + Math.min(1, Math.max(0, f)) * (max - min), min, max, step);
  }
</script>

<div class="vs" class:inactive class:readonly>
  <div
    bind:this={box}
    class="hit"
    class:dragging={sl.dragging}
    role="slider"
    tabindex={inactive ? -1 : 0}
    aria-label={label}
    aria-orientation="vertical"
    aria-valuemin={min}
    aria-valuemax={max}
    aria-valuenow={shown}
    aria-valuetext={shown === undefined ? undefined : format(shown)}
    aria-disabled={disabled || undefined}
    aria-readonly={readonly || undefined}
    onpointerdown={sl.onpointerdown}
    onpointermove={sl.onpointermove}
    onpointerup={sl.onpointerup}
    onpointercancel={sl.onpointercancel}
    onlostpointercapture={sl.onpointercancel}
    onkeydown={sl.onkeydown}
    onblur={sl.flush}
  >
    <span class="track" aria-hidden="true">
      {#if fillPct > 0}<span class="fill" style:height="{fillPct}%"></span>{/if}
    </span>
    {#if shown !== undefined && (!readonly || changing)}
      <span class="mark" class:live={sl.dragging} style:bottom="{markPct}%" aria-hidden="true">
        {#if changing}<span class="bubble">{format(shown)}</span>{/if}
      </span>
    {/if}
  </div>
</div>

<style>
  .vs {
    position: relative;
    height: 100%;
    width: 2.75rem;
    flex: none;
  }
  /* The grab area is as wide as a finger; the bar in it is slim. */
  .hit {
    position: absolute;
    inset: 0;
    display: flex;
    justify-content: center;
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    -webkit-tap-highlight-color: transparent;
    cursor: pointer;
    outline: none;
    border-radius: var(--radius-m);
  }
  .inactive .hit {
    cursor: default;
  }
  .hit:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 0;
  }
  .track {
    position: relative;
    align-self: stretch;
    width: 1rem;
    border-radius: 999px;
    background: var(--color-surface-sunken);
    overflow: hidden;
  }
  .fill {
    position: absolute;
    inset: auto 0 0 0;
    background: var(--color-on);
    transition: height 0.3s;
  }
  .mark {
    position: absolute;
    left: 50%;
    width: 1.75rem;
    height: 0.5rem;
    margin-bottom: -0.25rem;
    transform: translateX(-50%);
    border-radius: 999px;
    background: var(--color-surface-raised);
    border: 2px solid var(--color-on);
    box-sizing: border-box;
    pointer-events: none;
    transition: bottom 0.2s;
  }
  .mark.live {
    transition: none;
    border-width: 3px;
  }
  .readonly .mark {
    border-color: var(--color-text-muted);
  }
  .bubble {
    position: absolute;
    left: calc(100% + var(--space-2));
    top: 50%;
    transform: translateY(-50%);
    padding: 0.15rem 0.5rem;
    border-radius: var(--radius-m);
    background: var(--color-text);
    color: var(--color-surface-raised);
    font-size: var(--font-size-s);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    z-index: 2;
  }
  .inactive .track {
    opacity: 0.6;
  }
  @media (prefers-reduced-motion: reduce) {
    .fill,
    .mark {
      transition: none;
    }
  }
</style>
