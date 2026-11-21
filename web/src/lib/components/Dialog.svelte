<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';

  /**
   * A modal dialog: Escape cancels, focus moves into it and back afterwards.
   * wide: room for full controls (details overlay); closable: a close button
   * in the header. A dialog opened inside another one handles its keys alone.
   */
  let {
    title,
    oncancel,
    children,
    wide = false,
    closable = false
  }: { title: string; oncancel: () => void; children: Snippet; wide?: boolean; closable?: boolean } = $props();

  const id = `dlg-${Math.random().toString(36).slice(2)}`;
  let box = $state<HTMLDivElement>();

  onMount(() => {
    const before = document.activeElement as HTMLElement | null;
    (box?.querySelector<HTMLElement>(FOCUSABLE) ?? box)?.focus();
    return () => before?.focus?.();
  });

  const FOCUSABLE = 'input:not([disabled]), select:not([disabled]), textarea:not([disabled]), button:not([disabled]), a[href]';

  // Escape cancels; Tab and Shift+Tab cycle inside the dialog.
  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      oncancel();
      return;
    }
    if (e.key !== 'Tab' || !box) return;
    e.stopPropagation();
    const items = [...box.querySelectorAll<HTMLElement>(FOCUSABLE)];
    if (items.length === 0) {
      e.preventDefault();
      box.focus();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const active = document.activeElement;
    if (e.shiftKey && (active === first || !box.contains(active))) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && (active === last || !box.contains(active))) {
      e.preventDefault();
      first.focus();
    }
  }
</script>

<div class="backdrop">
  <div class="dialog" class:wide role="dialog" aria-modal="true" aria-labelledby={id} bind:this={box} {onkeydown} tabindex="-1">
    <div class="head">
      <h2 {id}>{title}</h2>
      {#if closable}
        <button type="button" class="close secondary" aria-label={t('common.close')} onclick={oncancel}>
          <span aria-hidden="true">×</span>
        </button>
      {/if}
    </div>
    {@render children()}
  </div>
</div>

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    z-index: 50;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 1rem;
    background: rgb(0 0 0 / 0.45);
  }
  .dialog {
    width: min(24rem, 100%);
    background: var(--color-surface);
    color: var(--color-text);
    border-radius: 1rem;
    padding: 1.25rem;
    max-height: calc(100dvh - 2rem);
    overflow-y: auto;
    box-sizing: border-box;
    box-shadow: 0 8px 32px rgb(0 0 0 / 0.3);
  }
  .dialog.wide {
    width: min(36rem, 100%);
  }
  .head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0 0 0.75rem;
  }
  h2 {
    margin: 0;
    font-size: 1.15rem;
  }
  .close {
    flex: none;
    width: 2.75rem;
    height: 2.75rem;
    margin: -0.5rem -0.5rem 0 0;
    padding: 0;
    font-size: var(--font-size-xl);
    line-height: 1;
  }
</style>
