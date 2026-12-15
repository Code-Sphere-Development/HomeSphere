<script lang="ts">
  import type { Snippet } from 'svelte';
  import { mdiMagnify } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { t } from '$lib/i18n';

  /**
   * The bar above every admin list: the search field with a magnifier and a
   * "… suchen" placeholder (its label is visible to screen readers only),
   * and to the right the filters and the sort order of the page. On a
   * narrow screen the search takes the first row, the rest wraps below it.
   * Only the layout lives here: the page (or DataTable, FilterBar) keeps
   * the query, the filter logic and the sorting.
   */
  let {
    value = $bindable(''),
    placeholder,
    label = t('common.search'),
    onchange,
    filters,
    sort,
    search = true
  }: {
    /** The search query. */
    value?: string;
    /** "Geräte suchen": says what is searched. */
    placeholder: string;
    /** The accessible name of the field (default: "Suche"). */
    label?: string;
    /** The query was committed (Enter or leaving the field): for pages that search on the server. */
    onchange?: () => void;
    /** Filter controls (selects, a filter button …). */
    filters?: Snippet;
    /** The sort control. */
    sort?: Snippet;
    /** Without search the bar holds only its slots. */
    search?: boolean;
  } = $props();
</script>

<div class="toolbar">
  {#if search}
    <label class="search">
      <span class="sr">{label}</span>
      <span class="glyph" aria-hidden="true"><Icon path={mdiMagnify} size="1.25rem" /></span>
      <input type="search" bind:value {placeholder} autocomplete="off" {onchange} />
    </label>
  {/if}
  {#if filters || sort}
    <div class="tools">
      {#if filters}{@render filters()}{/if}
      {#if sort}{@render sort()}{/if}
    </div>
  {/if}
</div>

<style>
  .toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: var(--space-3);
  }
  .search {
    position: relative;
    display: block;
    flex: 1 1 16rem;
    max-width: 28rem;
    min-width: 0;
  }
  .glyph {
    position: absolute;
    inset-block: 0;
    inset-inline-start: var(--space-3);
    display: flex;
    align-items: center;
    color: var(--color-text-muted);
    pointer-events: none;
  }
  .search input {
    width: 100%;
    box-sizing: border-box;
    padding-inline-start: calc(var(--space-3) + 1.25rem + var(--space-2));
  }
  .tools {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: var(--space-3);
    min-width: 0;
  }
  /* Phone: the search uses the whole row; filters and sorting follow below. */
  @media (max-width: 600px) {
    .search {
      flex-basis: 100%;
      max-width: none;
    }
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
