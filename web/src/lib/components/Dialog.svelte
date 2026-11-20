<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';

  /** A modal dialog: Escape cancels, focus moves into it and back afterwards. */
  let { title, oncancel, children }: { title: string; oncancel: () => void; children: Snippet } = $props();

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
      oncancel();
      return;
    }
    if (e.key !== 'Tab' || !box) return;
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
  <div class="dialog" role="dialog" aria-modal="true" aria-labelledby={id} bind:this={box} {onkeydown} tabindex="-1">
    <h2 {id}>{title}</h2>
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
    background: var(--surface);
    color: var(--text);
    border-radius: 1rem;
    padding: 1.25rem;
    max-height: calc(100dvh - 2rem);
    overflow-y: auto;
    box-sizing: border-box;
    box-shadow: 0 8px 32px rgb(0 0 0 / 0.3);
  }
  h2 {
    margin: 0 0 0.75rem;
    font-size: 1.15rem;
  }
</style>
