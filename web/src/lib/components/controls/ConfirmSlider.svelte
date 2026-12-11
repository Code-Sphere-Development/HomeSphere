<script lang="ts">
  import { t } from '$lib/i18n';

  /**
   * Swipe to confirm (Spec 7.14 "Sicher voreingestellt"): the action runs
   * only when the handle reaches the end. A tap, a click, Enter, Space or a
   * single key press never completes it. Pointer: drag the handle to the
   * end. Keyboard: hold (or press repeatedly) the right arrow key until
   * 100 %; letting go early (focus lost, pointer released, 1.5 s without
   * a key) springs back. After completing, keys are ignored until released,
   * so a held key cannot run the action a second time.
   */
  let {
    label,
    ariaLabel,
    disabled = false,
    oncomplete
  }: { label: string; ariaLabel?: string; disabled?: boolean; oncomplete: () => void } = $props();

  const STEP = 10;
  const DONE_AT = 95; // pointer: close enough to the end
  const IDLE_RESET = 1500; // keyboard progress expires after this pause

  let value = $state(0);
  let track = $state<HTMLDivElement>();
  let drag: { pointerId: number; startX: number; startValue: number; width: number } | null = null;
  // Set when the keyboard completed the slider; cleared by releasing the key.
  let holdAfterDone = false;
  let idleTimer: ReturnType<typeof setTimeout> | null = null;

  function stopIdleTimer() {
    if (idleTimer !== null) clearTimeout(idleTimer);
    idleTimer = null;
  }

  $effect(() => stopIdleTimer); // on destroy

  function finish() {
    value = 0;
    drag = null;
    stopIdleTimer();
    oncomplete();
  }

  function onkeydown(e: KeyboardEvent) {
    if (disabled || holdAfterDone) {
      if (holdAfterDone) e.preventDefault();
      return;
    }
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
      e.preventDefault();
      value = Math.min(100, value + STEP);
      stopIdleTimer();
      if (value >= 100) {
        holdAfterDone = true;
        finish();
      } else {
        idleTimer = setTimeout(() => {
          idleTimer = null;
          if (!drag) value = 0;
        }, IDLE_RESET);
      }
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

  function onkeyup(e: KeyboardEvent) {
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') holdAfterDone = false;
  }

  function reset() {
    value = 0;
    drag = null;
    holdAfterDone = false;
    stopIdleTimer();
  }
</script>

<div class="slider" class:disabled bind:this={track}>
  <span class="hint" aria-hidden="true">{label}</span>
  <div class="fill" style:width="{value}%"></div>
  <div
    class="handle"
    role="slider"
    tabindex={disabled ? -1 : 0}
    aria-label={ariaLabel ?? label}
    aria-valuemin="0"
    aria-valuemax="100"
    aria-valuenow={Math.round(value)}
    aria-valuetext={t('controls.slider_value', { percent: Math.round(value) })}
    aria-disabled={disabled}
    style:left="calc({value}% * 0.8)"
    {onkeydown}
    {onkeyup}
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
    background: var(--color-bg);
    border: 1px solid var(--color-border);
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
    color: var(--color-text-muted);
    pointer-events: none;
  }
  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    background: color-mix(in srgb, var(--color-accent) 25%, transparent);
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
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-size: 1.3rem;
    cursor: grab;
  }
  .handle:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .disabled .handle {
    cursor: not-allowed;
  }
</style>
