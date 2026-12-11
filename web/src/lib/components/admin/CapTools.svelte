<script lang="ts">
  import Icon from '$lib/components/Icon.svelte';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';

  /**
   * The statistics and the settings button of a capability on the device page.
   * Without statistics an invisible placeholder keeps the pencils of all rows
   * in one column (reserve). Dimmed until hover or focus; always clearly
   * visible on touch screens.
   */
  let {
    name,
    onsettings,
    onstats,
    reserve = true
  }: { name: string; onsettings: () => void; onstats?: () => void; reserve?: boolean } = $props();
</script>

<div class="tools">
  {#if onstats}
    <button
      type="button"
      class="icon-btn"
      aria-label={t('admin.statistics.open_for', { name })}
      title={t('admin.statistics.open')}
      onclick={onstats}
    >
      <Icon path={appIcons.chart} size="1.1em" />
    </button>
  {:else if reserve}
    <span class="icon-btn blank" aria-hidden="true"></span>
  {/if}
  <button
    type="button"
    class="icon-btn"
    aria-label={t('admin.devices.cap_settings_for', { name })}
    title={t('admin.devices.cap_settings')}
    onclick={onsettings}
  >
    <Icon path={appIcons.edit} size="1.1em" />
  </button>
</div>

<style>
  .tools {
    display: flex;
    gap: 0.1rem;
    flex: none;
    opacity: 0.45;
    transition: opacity 0.15s;
  }
  /* The row (or bar) around it lights the tools up on hover and focus. */
  :global(.cap-row:hover) .tools,
  :global(.cap-row:focus-within) .tools,
  :global(.cap-hero:hover) .tools,
  :global(.cap-hero:focus-within) .tools,
  .tools:hover,
  .tools:focus-within {
    opacity: 1;
  }
  @media (pointer: coarse) {
    .tools {
      opacity: 0.85;
    }
  }
  .icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex: none;
    box-sizing: border-box;
    width: 2rem;
    height: 2rem;
    min-height: 2rem;
    min-width: 2rem;
    padding: 0;
    border: 0;
    border-radius: var(--radius-m);
    background: none;
    color: var(--color-text-muted);
    cursor: pointer;
  }
  .icon-btn:hover,
  .icon-btn:focus-visible {
    background: var(--color-surface-sunken);
    color: var(--color-text);
    filter: none;
  }
  .icon-btn.blank {
    visibility: hidden;
  }
  /* Touch: a full-size tap target. */
  @media (pointer: coarse) {
    .icon-btn {
      width: var(--control-height);
      height: var(--control-height);
      min-height: var(--control-height);
    }
  }
</style>
