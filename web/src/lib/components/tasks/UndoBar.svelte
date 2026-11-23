<script lang="ts">
  import { t } from '$lib/i18n';

  /**
   * The hint bar after ticking a task off: what was done and "Rückgängig"
   * (the parent removes it after 10 seconds). A message replaces the bar
   * content when something went wrong.
   */
  let {
    text,
    busy = false,
    onundo
  }: {
    text: string;
    busy?: boolean;
    /** Absent: no undo button (only the text, e.g. an error). */
    onundo?: () => void;
  } = $props();
</script>

<div class="undo" role="status">
  <span>{text}</span>
  {#if onundo}
    <button type="button" class="secondary" disabled={busy} onclick={onundo}>{t('tasks.list.undo')}</button>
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
  .undo button {
    flex: none;
  }
</style>
