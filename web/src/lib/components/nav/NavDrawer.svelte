<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import type { NavModel } from '$lib/nav';
  import Sidebar from './Sidebar.svelte';

  /**
   * Phone navigation: the sidebar as an off-canvas drawer from the left. The
   * scrim, Escape, the close button, a swipe to the left and navigating
   * (the parent closes on a route change) close it. Focus moves in and, on
   * closing, back to whatever opened it; Tab stays inside; the page behind
   * does not scroll.
   */
  let { model, path, id, onclose }: { model: NavModel; path: string; id: string; onclose: () => void } = $props();

  let panel = $state<HTMLElement>();

  onMount(() => {
    const opener = document.activeElement as HTMLElement | null;
    const overflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    focusables()[0]?.focus();
    return () => {
      document.body.style.overflow = overflow;
      opener?.focus?.();
    };
  });

  function focusables(): HTMLElement[] {
    return Array.from(panel?.querySelectorAll<HTMLElement>('a[href], button:not(:disabled)') ?? []);
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onclose();
    } else if (e.key === 'Tab') {
      const items = focusables();
      if (items.length === 0) return;
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement;
      if (!panel?.contains(active)) {
        e.preventDefault();
        first.focus();
      } else if (e.shiftKey && active === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && active === last) {
        e.preventDefault();
        first.focus();
      }
    }
  }

  // Swipe to the left closes (mostly horizontal, far enough).
  let start: { x: number; y: number } | null = null;
  function ontouchstart(e: TouchEvent) {
    const p = e.touches[0];
    start = p ? { x: p.clientX, y: p.clientY } : null;
  }
  function ontouchend(e: TouchEvent) {
    const p = e.changedTouches[0];
    if (start && p) {
      const dx = p.clientX - start.x;
      const dy = p.clientY - start.y;
      if (dx < -60 && Math.abs(dx) > Math.abs(dy) * 1.5) onclose();
    }
    start = null;
  }
</script>

<svelte:window {onkeydown} />

<div class="scrim" data-testid="nav-scrim" role="presentation" onclick={onclose}></div>
<div class="panel" {id} role="dialog" aria-modal="true" tabindex="-1" aria-label={t('nav.label')} bind:this={panel} {ontouchstart} {ontouchend}>
  <Sidebar {model} {path} drawer {onclose} />
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 40;
    background: rgb(0 0 0 / 0.45);
  }
  /* The safe-area insets pad the panel: the notch / home indicator never cover entries. */
  .panel {
    position: fixed;
    inset-block: 0;
    inset-inline-start: 0;
    z-index: 41;
    box-sizing: border-box;
    width: min(20rem, 85vw);
    padding: env(safe-area-inset-top) 0 env(safe-area-inset-bottom) env(safe-area-inset-left);
    background: var(--color-surface);
    border-right: 1px solid var(--color-border);
    box-shadow: var(--shadow-2);
    overflow: hidden;
  }
  @media (prefers-reduced-motion: no-preference) {
    .panel {
      animation: slide-in 160ms ease-out;
    }
    .scrim {
      animation: fade-in 160ms ease-out;
    }
  }
  @keyframes slide-in {
    from {
      transform: translateX(-100%);
    }
  }
  @keyframes fade-in {
    from {
      opacity: 0;
    }
  }
</style>
