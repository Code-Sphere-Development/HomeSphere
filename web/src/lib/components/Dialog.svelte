<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';

  /** A modal dialog: Escape cancels, focus moves into it and back afterwards. */
  let { title, oncancel, children }: { title: string; oncancel: () => void; children: Snippet } = $props();

  const id = `dlg-${Math.random().toString(36).slice(2)}`;
  let box = $state<HTMLDivElement>();

  onMount(() => {
    const before = document.activeElement as HTMLElement | null;
    box?.querySelector<HTMLElement>('input, select, textarea, button')?.focus();
    return () => before?.focus?.();
  });

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      oncancel();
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
    box-shadow: 0 8px 32px rgb(0 0 0 / 0.3);
  }
  h2 {
    margin: 0 0 0.75rem;
    font-size: 1.15rem;
  }
</style>
