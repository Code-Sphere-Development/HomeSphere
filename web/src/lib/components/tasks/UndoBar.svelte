<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { t } from '$lib/i18n';

  /**
   * The hint bar after ticking a task off: what was done and "Rückgängig"
   * (the parent clears it after 10 seconds). A message replaces the bar
   * content when something went wrong.
   *
   * The live region is always there, empty while there is nothing to say,
   * so screen readers announce the text when it is put in. A new bar with
   * "Rückgängig" takes the focus (the ticked button may be gone after the
   * reload).
   */
  let {
    text,
    busy = false,
    onundo
  }: {
    /** "": nothing to show. */
    text: string;
    busy?: boolean;
    /** Absent: no undo button (only the text, e.g. an error). */
    onundo?: () => void;
  } = $props();

  let button = $state<HTMLButtonElement | null>(null);
  let wantFocus = $state(false);
  $effect(() => {
    if (text && onundo) untrack(() => (wantFocus = true));
  });
  $effect(() => {
    if (!wantFocus || busy || !button) return;
    const b = button;
    untrack(() => (wantFocus = false));
    void tick().then(() => b.focus());
  });
</script>

<div class="undo" class:empty={!text} role="status" aria-live="polite">
  {#if text}
    <span>{text}</span>
    {#if onundo}
      <button type="button" class="secondary" disabled={busy} onclick={onundo} bind:this={button}>{t('tasks.list.undo')}</button>
    {/if}
  {/if}
</div>

<style>
  .undo {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    font-size: var(--font-size-s);
  }
  .undo.empty {
    padding: 0;
    border: 0;
    background: none;
  }
  .undo button {
    flex: none;
  }
</style>
