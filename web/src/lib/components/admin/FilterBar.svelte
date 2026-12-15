<script lang="ts">
  import type { Snippet } from 'svelte';
  import ListToolbar from './ListToolbar.svelte';
  import { t } from '$lib/i18n';
  import type { FilterChip } from '$lib/admin/table';

  /**
   * The filter bar above an admin table: the search (a ListToolbar, shown
   * when `placeholder` is given) stays visible; the other filters sit behind a "Filter" button
   * with the number of active ones and open as a panel. Active filters show
   * as removable chips with "Filter zurücksetzen". The bar keeps the common
   * gap to the table (.filters).
   */
  let {
    query = $bindable(''),
    placeholder,
    searchLabel,
    onsearch,
    children,
    chips = [],
    onreset,
    id = 'filters'
  }: {
    /** The search query (bind it); the search field is shown when `placeholder` is set. */
    query?: string;
    /** "Geräte suchen": says what is searched. */
    placeholder?: string;
    /** The accessible name of the search field (default: "Suche"). */
    searchLabel?: string;
    /** The query was committed: for pages that search on the server. */
    onsearch?: () => void;
    /** The filter fields of the panel. */
    children: Snippet;
    chips?: FilterChip[];
    onreset: () => void;
    /** Unique per page when a page has several bars. */
    id?: string;
  } = $props();

  let open = $state(false);
  const count = $derived(chips.length);
</script>

<div class="filters bar">
  <ListToolbar bind:value={query} placeholder={placeholder ?? ''} label={searchLabel} onchange={onsearch} search={placeholder !== undefined}>
    {#snippet filters()}
      <button type="button" class="secondary toggle" aria-expanded={open} aria-controls={open ? `${id}-panel` : undefined} onclick={() => (open = !open)}>
        {count > 0 ? t('admin.filter.button_count', { count }) : t('admin.filter.button')}
      </button>
    {/snippet}
  </ListToolbar>
  {#if open}
    <div class="panel" id={`${id}-panel`} role="group" aria-label={t('admin.filter.button')}>
      {@render children()}
    </div>
  {/if}
  {#if count > 0}
    <div class="chips">
      <span class="sr">{t('admin.filter.active')}</span>
      {#each chips as c (c.key)}
        <button type="button" class="chip" aria-label={t('admin.filter.remove', { name: c.label })} onclick={c.remove}>
          {c.label}<span aria-hidden="true"> ×</span>
        </button>
      {/each}
      <button type="button" class="link" onclick={onreset}>{t('admin.filter.reset')}</button>
    </div>
  {/if}
</div>

<style>
  .bar {
    display: grid;
    gap: var(--space-3);
  }
  .toggle {
    min-height: var(--control-height);
  }
  .panel {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(12rem, 1fr));
    align-items: end;
    gap: var(--space-3);
    padding: var(--space-4);
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-l);
    background: var(--color-surface);
  }
  .panel :global(select),
  .panel :global(input:not([type='checkbox'])) {
    width: 100%;
    min-width: 0;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  .chip {
    padding: var(--space-1) var(--space-3);
    border-radius: 999px;
    border: 1px solid var(--color-border);
    background: var(--color-surface-raised);
    color: var(--color-text);
    font-weight: 500;
    font-size: var(--font-size-s);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
