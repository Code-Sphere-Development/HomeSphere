<script lang="ts">
  import { mdiMagnify } from '@mdi/js';
  import { t } from '$lib/i18n';
  import { searchOpen } from '$lib/stores/search';
  import Icon from '../Icon.svelte';

  /**
   * The trigger of the global search. "field": the search field at the top of
   * the sidebar (label and shortcut; icon only when the sidebar is folded);
   * "icon": the magnifier of the phone's header, next to the bell.
   */
  let { variant = 'icon' }: { variant?: 'field' | 'icon' } = $props();

  const mac = typeof navigator !== 'undefined' && /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent);
</script>

<button
  type="button"
  class="trigger {variant}"
  class:secondary={variant === 'icon'}
  aria-label={t('search.open')}
  aria-haspopup="dialog"
  title={t('search.open')}
  onclick={() => searchOpen.set(true)}
>
  <Icon path={mdiMagnify} size="1.25rem" />
  {#if variant === 'field'}
    <span class="text label">{t('search.button')}</span>
    <kbd class="label">{mac ? '⌘K' : 'Ctrl K'}</kbd>
  {/if}
</button>

<style>
  .trigger.icon {
    display: inline-grid;
    place-items: center;
    width: var(--control-height);
    height: var(--control-height);
    padding: 0;
  }
  .trigger.field {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    width: 100%;
    min-height: 2.5rem;
    padding: 0 var(--space-3);
    background: var(--color-bg);
    color: var(--color-text-muted);
    border: 1px solid var(--color-border);
    font-weight: 400;
    white-space: nowrap;
  }
  .trigger.field:hover:not(:disabled) {
    filter: none;
    border-color: color-mix(in srgb, var(--color-text) 30%, var(--color-border));
  }
  .text {
    flex: 1;
    text-align: start;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  kbd {
    flex: none;
    padding: 0 var(--space-1);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-s);
    background: var(--color-surface);
    font: inherit;
    font-size: var(--font-size-xs);
  }
  /* Folded sidebar: only the magnifier (the label stays for screen readers, like the nav labels). */
  :global(.icon-only) .trigger.field {
    justify-content: center;
    padding: 0;
    border-color: transparent;
    background: none;
    color: var(--color-text);
  }
  :global(.icon-only) .trigger.field .label {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
