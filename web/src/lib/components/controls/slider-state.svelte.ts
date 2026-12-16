import { onDestroy, untrack } from 'svelte';
import { snap } from './arc';

/** ms of quiet after the last key press before the command goes out. */
const KEY_DELAY = 600;
/** ms a sent value is kept when the device does not report anything new. */
const HOLD_MAX = 10000;

export interface SliderBounds {
  min: number;
  max: number;
  step: number;
  /** Size of Page up/down; default ten steps. */
  pageStep?: number;
}

export interface SliderInput {
  bounds: () => SliderBounds;
  /** The reported value; undefined: nothing to operate. */
  value: () => number | undefined;
  /** Read-only, offline, no value: nothing can be operated. */
  inactive: () => boolean;
  /** Called once per gesture with the value on the grid; may return a promise of how the command ended ('sent', else the slider springs back). */
  oncommit: (v: number) => unknown;
  /** The element that holds the pointer capture and the focus. */
  box: () => HTMLElement | undefined;
  /** The value under a pointer event, or null where nothing can be grabbed. */
  valueAt: (e: PointerEvent) => number | null;
}

/**
 * The behaviour shared by the sliders of the details and the widgets (the arc dial, the
 * vertical bar): while dragging or typing only the display follows (`preview`); the value
 * is sent once, on release or after a short pause of the keyboard, and kept (`held`) until
 * the device reports something new. Escape or a cancelled pointer sends nothing; a refused
 * or failed command lets the value spring back. Call during component initialisation.
 */
export function createSliderState(o: SliderInput) {
  // Value under the finger / typed with the keys, not sent yet.
  let preview = $state<number | null>(null);
  // Value sent and not yet confirmed by a report.
  let held = $state<number | null>(null);
  let dragging = $state(false);
  let pointerId: number | null = null;
  let keyTimer: ReturnType<typeof setTimeout> | null = null;
  let holdTimer: ReturnType<typeof setTimeout> | null = null;

  const shown = $derived(preview ?? held ?? o.value());

  // A newer report ends the wait for the sent value.
  $effect(() => {
    void o.value();
    untrack(() => release());
  });
  // Operation ends (offline, read-only): drop anything half done.
  $effect(() => {
    if (o.inactive()) untrack(() => cancel());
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
    if (v === o.value()) return;
    held = v;
    clearHold();
    holdTimer = setTimeout(release, HOLD_MAX);
    void Promise.resolve(o.oncommit(v)).then((outcome) => {
      // Refused, cancelled (PIN) or failed: back to what the device reports.
      if (outcome !== undefined && outcome !== 'sent' && held === v) release();
    });
  }

  function flush() {
    clearKey();
    if (preview !== null && !dragging) commit(preview);
  }

  return {
    get preview() {
      return preview;
    },
    get dragging() {
      return dragging;
    },
    /** What the slider shows: the value under the finger, else the value sent, else the reported one. */
    get shown() {
      return shown;
    },
    /** Sets a value from outside (a quick choice): shown at once, sent like a released drag. */
    set(v: number) {
      if (o.inactive()) return;
      cancel();
      const b = o.bounds();
      commit(snap(v, b.min, b.max, b.step));
    },
    flush,
    onpointerdown(e: PointerEvent) {
      if (o.inactive() || e.button > 0 || dragging) return;
      const v = o.valueAt(e);
      if (v === null) return;
      e.preventDefault();
      clearKey();
      const box = o.box();
      box?.focus({ preventScroll: true });
      try {
        box?.setPointerCapture?.(e.pointerId);
      } catch {
        /* no capture: moves outside are lost, release still ends it */
      }
      pointerId = e.pointerId;
      dragging = true;
      preview = v;
    },
    onpointermove(e: PointerEvent) {
      if (!dragging || e.pointerId !== pointerId) return;
      const v = o.valueAt(e);
      if (v !== null) preview = v;
    },
    onpointerup(e: PointerEvent) {
      if (!dragging || e.pointerId !== pointerId) return;
      const v = o.valueAt(e) ?? preview;
      dragging = false;
      pointerId = null;
      if (v !== null) commit(v);
    },
    onpointercancel(e: PointerEvent) {
      if (!dragging || e.pointerId !== pointerId) return;
      cancel();
    },
    /** Arrows = one step, Page up/down = pageStep, Home/End = min/max; sent after a short pause, never once per key repeat. */
    onkeydown(e: KeyboardEvent) {
      if (dragging) {
        if (e.key === 'Escape') {
          // Only ends the drag; the dialog around stays open.
          e.preventDefault();
          e.stopPropagation();
          try {
            if (pointerId !== null) o.box()?.releasePointerCapture?.(pointerId);
          } catch {
            /* already released */
          }
          cancel();
        }
        return;
      }
      if (o.inactive() || e.altKey || e.ctrlKey || e.metaKey) return;
      const { min, max, step, pageStep } = o.bounds();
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
  };
}
