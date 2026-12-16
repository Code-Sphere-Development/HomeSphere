<script lang="ts">
  import { t } from '$lib/i18n';
  import { lightsOffNotice, showNotice } from '$lib/lights-off';
</script>

<!-- The result of "Aus" / "Alle aus": announced politely, with "Rückgängig" for a few seconds. The live region stays in the page so a notice is read out when it appears. -->
<div class="host" role="status" aria-live="polite" aria-atomic="true">
  {#if $lightsOffNotice}
    {@const n = $lightsOffNotice}
    <div class="notice">
      <span class="text">{n.text}</span>
      {#if n.undo}
        <button type="button" class="undo" onclick={() => n.undo?.()}>{t('dashboard.lights_off.undo')}</button>
      {/if}
      <button type="button" class="close" aria-label={t('dashboard.lights_off.dismiss')} onclick={() => showNotice(null)}>
        <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" stroke="currentColor" stroke-width="2" stroke-linecap="round" fill="none" /></svg>
      </button>
    </div>
  {/if}
</div>

<style>
  .host {
    position: fixed;
    inset-inline: var(--space-4);
    bottom: max(var(--space-4), env(safe-area-inset-bottom));
    z-index: 40;
    display: flex;
    justify-content: center;
    pointer-events: none;
  }
  .notice {
    pointer-events: auto;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    max-width: 100%;
    padding: var(--space-1) var(--space-1) var(--space-1) var(--space-4);
    border-radius: var(--radius-l);
    background: var(--color-text);
    color: var(--color-bg);
    box-shadow: var(--shadow-2);
    font-size: var(--font-size-s);
  }
  .text {
    min-width: 0;
    padding: var(--space-2) 0;
  }
  button {
    flex: none;
    min-width: 2.75rem;
    min-height: 2.75rem;
    border: 0;
    border-radius: var(--radius-m);
    background: none;
    color: inherit;
    font: inherit;
    font-weight: 600;
    cursor: pointer;
  }
  .undo {
    padding: 0 var(--space-3);
    text-decoration: underline;
  }
  button:hover {
    background: color-mix(in srgb, currentColor 14%, transparent);
  }
  button:focus-visible {
    outline: 3px solid var(--color-bg);
    outline-offset: -3px;
  }
</style>
