<script lang="ts">
  import { t } from '$lib/i18n';

  /**
   * Swipe to confirm (Spec 7.14 "Sicher voreingestellt"): the action runs
   * only when the handle reaches the end. A tap, a click, Enter, Space or a
   * single key press never completes it. Pointer: drag the handle to the
   * end. Keyboard: hold (or press repeatedly) the right arrow key until
   * 100 %; letting go early (focus lost, pointer released) springs back.
   */
  let {
    label,
    disabled = false,
    oncomplete
  }: { label: string; disabled?: boolean; oncomplete: () => void } = $props();

  const STEP = 10;
  const DONE_AT = 95; // pointer: close enough to the end

  let value = $state(0);
  let track = $state<HTMLDivElement>();
  let drag: { pointerId: number; startX: number; startValue: number; width: number } | null = null;

  function finish() {
    value = 0;
    drag = null;
    oncomplete();
  }

  function onkeydown(e: KeyboardEvent) {
    if (disabled) return;
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
      e.preventDefault();
      value = Math.min(100, value + STEP);
      if (value >= 100) finish();
    } else if (e.key === 'ArrowLeft' || e.key === 'ArrowDown' || e.key === 'Home' || e.key === 'Escape') {
      e.preventDefault();
      value = 0;
    }
    // Enter, Space, End, PageUp: deliberately nothing.
  }

  function travel(): number {
    const w = track?.getBoundingClientRect().width ?? 0;
    return Math.max(0, w * 0.8); // the handle takes about a fifth of the track
  }

  function onpointerdown(e: PointerEvent) {
    if (disabled) return;
    drag = { pointerId: e.pointerId, startX: e.clientX, startValue: value, width: travel() };
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
  }

  function onpointermove(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.pointerId || drag.width <= 0) return;
    const dx = e.clientX - drag.startX;
    value = Math.max(0, Math.min(100, drag.startValue + (dx / drag.width) * 100));
  }

  function onpointerup(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.pointerId) return;
    if (value >= DONE_AT) finish();
    else {
      value = 0;
      drag = null;
    }
  }

  function reset() {
    value = 0;
    drag = null;
  }
</script>

<div class="slider" class:disabled bind:this={track}>
  <span class="hint" aria-hidden="true">{label}</span>
  <div class="fill" style:width="{value}%"></div>
  <div
    class="handle"
    role="slider"
    tabindex={disabled ? -1 : 0}
    aria-label={label}
    aria-valuemin="0"
    aria-valuemax="100"
    aria-valuenow={Math.round(value)}
    aria-valuetext={t('controls.slider_value', { percent: Math.round(value) })}
    aria-disabled={disabled}
    style:left="calc({value}% * 0.8)"
    {onkeydown}
    {onpointerdown}
    {onpointermove}
    {onpointerup}
    onpointercancel={reset}
    onblur={reset}
  >
    <span aria-hidden="true">»</span>
  </div>
</div>

<style>
  .slider {
    position: relative;
    height: 2.75rem;
    border-radius: 1.4rem;
    background: var(--bg);
    border: 1px solid var(--border);
    overflow: hidden;
    user-select: none;
    touch-action: none;
  }
  .slider.disabled {
    opacity: 0.55;
  }
  .hint {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding-left: 20%;
    font-size: 0.9rem;
    color: var(--muted);
    pointer-events: none;
  }
  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    background: color-mix(in srgb, var(--accent) 25%, transparent);
    pointer-events: none;
  }
  .handle {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 20%;
    min-width: 2.75rem;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 1.4rem;
    background: var(--accent);
    color: var(--accent-text);
    font-size: 1.3rem;
    cursor: grab;
  }
  .handle:focus-visible {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }
  .disabled .handle {
    cursor: not-allowed;
  }
</style>
