<script lang="ts" generics="R">
  import type { Snippet } from 'svelte';
  import { goto } from '$app/navigation';
  import { mdiFilterOffOutline, mdiInboxOutline } from '@mdi/js';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import ListToolbar from './ListToolbar.svelte';
  import { locale, t } from '$lib/i18n';

  import type { Column, Sort } from '$lib/admin/table';

  /** The width of the table (px) up to which its rows are cards; keep in sync with the container query below. */
  const CARD_BELOW = 880;

  let {
    columns,
    rows,
    rowKey,
    defaultSort,
    caption,
    searchable = false,
    searchPlaceholder,
    filters,
    cell,
    card,
    actions,
    hasMore = false,
    onmore,
    onreorder,
    rowHref,
    empty,
    emptyTitle,
    emptyActions,
    filtered = false,
    onreset
  }: {
    columns: Column<R>[];
    rows: R[];
    rowKey: (row: R) => string;
    /** Mandatory: no table shows rows in an implicit order. */
    defaultSort: Sort;
    caption: string;
    searchable?: boolean;
    /** What the search field says ("Geräte suchen"); default: "Einträge suchen". */
    searchPlaceholder?: string;
    /** Filter controls shown right of the search field (the page keeps the filter logic). */
    filters?: Snippet;
    /** Custom cell content; `text` is the plain value. */
    cell?: Snippet<[R, Column<R>, string]>;
    /**
     * A page's own card for a row, used instead of the generic "label: value"
     * pairs while the table is narrow (CARD_BELOW). The wide table is unchanged;
     * tables without this keep the generic card.
     */
    card?: Snippet<[R]>;
    actions?: Snippet<[R]>;
    /** Cursor pagination: more rows can be fetched with onmore. */
    hasMore?: boolean;
    onmore?: () => void;
    /** Rows can be dragged while the default order is shown. */
    onreorder?: (fromKey: string, toKey: string) => void;
    /**
     * The whole row opens this page on a click (pointer users); keyboard
     * users take the real link a cell renders to the same page.
     */
    rowHref?: (row: R) => string;
    /** The sentence of the empty state (no rows at all). */
    empty?: string;
    /** Its title (default: "Keine Einträge"). */
    emptyTitle?: string;
    /** Next steps shown in the empty state (buttons, links). */
    emptyActions?: Snippet;
    /** The caller already filtered rows: no rows then means "Keine Treffer", not "no entries". */
    filtered?: boolean;
    /** Resets the caller's filters (the search box is reset here). */
    onreset?: () => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  const initial = defaultSort;
  // svelte-ignore state_referenced_locally
  if (!initial || !columns.some((c) => c.key === initial.key)) {
    throw new Error('DataTable: defaultSort must name a column');
  }

  let sort = $state<Sort>({ ...initial });
  let query = $state('');
  let dragFrom = $state<string | null>(null);
  // The table's own width (not the window's): below CARD_BELOW the rows are cards (as the container query in the style).
  let width = $state(0);
  const ownCard = $derived(!!card && width > 0 && width <= CARD_BELOW);

  const valueOf = (row: R, col: Column<R>) =>
    col.value ? col.value(row) : ((row as Record<string, unknown>)[col.key] as string | number | boolean | null | undefined);

  const sortOf = (row: R, col: Column<R>) => (col.sortValue ? col.sortValue(row) : valueOf(row, col));

  const text = (v: unknown): string => (v === null || v === undefined ? '' : String(v));

  function compare(a: unknown, b: unknown, loc: string): number {
    if (Array.isArray(a) || Array.isArray(b)) {
      const x = Array.isArray(a) ? a : [a];
      const y = Array.isArray(b) ? b : [b];
      for (let i = 0; i < Math.max(x.length, y.length); i++) {
        const c = compare(x[i], y[i], loc);
        if (c !== 0) return c;
      }
      return 0;
    }
    const an = a === null || a === undefined || a === '';
    const bn = b === null || b === undefined || b === '';
    if (an || bn) return an === bn ? 0 : an ? 1 : -1; // empty values last
    if (typeof a === 'number' && typeof b === 'number') return a - b;
    if (typeof a === 'boolean' && typeof b === 'boolean') return Number(a) - Number(b);
    return text(a).localeCompare(text(b), loc, { numeric: true, sensitivity: 'base' });
  }

  const shown = $derived.by(() => {
    const col = columns.find((c) => c.key === sort.key)!;
    const q = query.trim().toLowerCase();
    const list = rows
      .map((row, i) => ({ row, i }))
      .filter(({ row }) => !q || columns.some((c) => text(valueOf(row, c)).toLowerCase().includes(q)));
    const sign = sort.dir === 'asc' ? 1 : -1;
    list.sort((x, y) => sign * compare(sortOf(x.row, col), sortOf(y.row, col), $locale) || x.i - y.i);
    return list.map((x) => x.row);
  });

  function toggle(col: Column<R>) {
    sort = sort.key === col.key ? { key: col.key, dir: sort.dir === 'asc' ? 'desc' : 'asc' } : { key: col.key, dir: 'asc' };
  }

  const reorderable = $derived(!!onreorder && sort.key === initial.key && sort.dir === 'asc' && !query.trim());

  // A click on a control or link of the row keeps its own meaning; so does
  // a click with a modifier or another button (new tab, selection, …).
  function rowClick(e: MouseEvent, row: R) {
    if (!rowHref || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    if ((e.target as Element).closest('a, button, input, select, textarea, label')) return;
    void goto(rowHref(row));
  }

  function drop(toKey: string) {
    if (dragFrom && dragFrom !== toKey) onreorder?.(dragFrom, toKey);
    dragFrom = null;
  }
</script>

{#if rows.length === 0 && !filtered}
  <!-- No entries at all: an explanation instead of an empty table head. -->
  <EmptyState level={null} icon={mdiInboxOutline} title={emptyTitle ?? t('admin.table.empty_title')} text={empty ?? ''} actions={emptyActions} />
{:else}
{#if searchable || filters}
  <div class="filters">
    <ListToolbar bind:value={query} placeholder={searchPlaceholder ?? t('admin.search.generic')} search={searchable} {filters} />
  </div>
{/if}

<!-- Card layout is chosen by the table's own width (container query), not the viewport. -->
<div class="dt" bind:clientWidth={width}>
{#if rows.length > 1 && columns.some((c) => c.sortable)}
  <!-- Phone (card layout): the column headers are hidden, so the sort order is chosen here. -->
  <div class="sortbar">
    <label class="field">
      <span>{t('admin.table.sort_by')}</span>
      <select value={sort.key} onchange={(e) => (sort = { key: e.currentTarget.value, dir: 'asc' })}>
        {#each columns.filter((c) => c.sortable || c.key === sort.key) as col (col.key)}
          <option value={col.key}>{col.label}</option>
        {/each}
      </select>
    </label>
    <button
      type="button"
      class="secondary dir"
      aria-label={sort.dir === 'asc' ? t('admin.table.sort_asc') : t('admin.table.sort_desc')}
      title={sort.dir === 'asc' ? t('admin.table.sort_asc') : t('admin.table.sort_desc')}
      onclick={() => (sort = { key: sort.key, dir: sort.dir === 'asc' ? 'desc' : 'asc' })}
    >
      <span aria-hidden="true">{sort.dir === 'asc' ? '▲' : '▼'}</span>
    </button>
  </div>
{/if}

<div class="wrap">
  <table aria-label={caption}>
    <thead>
      <tr>
        {#each columns as col (col.key)}
          <!-- aria-sort only where the user can sort: a fixed order (e.g. the dashboard order) is not "sorted by" the column it is attached to. -->
          <th scope="col" aria-sort={col.sortable && sort.key === col.key ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
            {#if col.sortable}
              <button type="button" class="link head" onclick={() => toggle(col)}>
                {col.label}
                <span aria-hidden="true">{sort.key === col.key ? (sort.dir === 'asc' ? '▲' : '▼') : ''}</span>
              </button>
            {:else}
              {col.label}
            {/if}
          </th>
        {/each}
        {#if actions}<th scope="col"><span class="sr">{t('admin.table.actions')}</span></th>{/if}
      </tr>
    </thead>
    <tbody>
      {#each shown as row (rowKey(row))}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions (the row's link is the keyboard way) -->
        <tr
          draggable={reorderable}
          class:draggable={reorderable}
          class:linked={!!rowHref}
          onclick={(e) => rowClick(e, row)}
          ondragstart={() => (dragFrom = rowKey(row))}
          ondragover={(e) => reorderable && e.preventDefault()}
          ondrop={(e) => {
            e.preventDefault();
            drop(rowKey(row));
          }}
        >
          {#if ownCard && card}
            <td class="cardcell" colspan={columns.length}>{@render card(row)}</td>
          {:else}
            {#each columns as col (col.key)}
              <td data-label={col.label}>
                {#if cell}{@render cell(row, col, text(valueOf(row, col)))}{:else}{text(valueOf(row, col))}{/if}
              </td>
            {/each}
          {/if}
          {#if actions}<td class="acts"><div class="acts-row">{@render actions(row)}</div></td>{/if}
        </tr>
      {/each}
    </tbody>
  </table>
</div>
</div>
{#if shown.length === 0}
  <!-- Rows exist (or the caller filtered them away) but nothing matches the search or filter. -->
  <EmptyState level={null} icon={mdiFilterOffOutline} title={t('admin.table.no_matches')}>
    {#snippet actions()}
      {#if query.trim() || onreset}
        <button
          type="button"
          class="secondary"
          onclick={() => {
            query = '';
            onreset?.();
          }}>{t('admin.table.reset_filters')}</button
        >
      {/if}
    {/snippet}
  </EmptyState>
{/if}
{/if}
{#if hasMore}
  <div class="actions"><button type="button" class="secondary" onclick={() => onmore?.()}>{t('admin.table.more')}</button></div>
{/if}

<style>
  .dt {
    container: dt / inline-size;
  }
  /* A table on a card: muted header, hairlines between rows, actions right. */
  .wrap {
    /* also the frame of the hidden column label, so it cannot widen the page */
    position: relative;
    overflow-x: auto;
    border-radius: var(--radius-l);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-1);
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--font-size-m);
  }
  th,
  td {
    text-align: left;
    padding: var(--space-2) var(--space-3);
    vertical-align: middle;
  }
  td {
    border-top: 1px solid var(--color-border-subtle);
  }
  tbody tr:hover {
    background: color-mix(in srgb, var(--color-text) 2.5%, transparent);
  }
  th {
    font-size: var(--font-size-xs);
    font-weight: 650;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--color-text-muted);
    white-space: nowrap;
    padding-block: var(--space-3) var(--space-2);
  }
  .head {
    color: inherit;
    text-decoration: none;
    padding: 0;
    font: inherit;
    letter-spacing: inherit;
    text-transform: inherit;
  }
  /* Touch (tablet): the sortable header is a full-size tap target. */
  @media (pointer: coarse) {
    .head {
      display: inline-flex;
      align-items: center;
      min-height: var(--control-height);
    }
    th {
      padding-block: 0;
    }
    /* A link in a cell (the name that opens the detail page) keeps its large tap area. */
    td :global(a:not(.btn)) {
      padding-block: 0.75rem;
      margin-block: -0.75rem;
    }
  }
  /* Same buttons as everywhere; they wrap instead of being cut off. */
  .acts-row {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    align-items: center;
    gap: var(--space-2);
  }
  .acts-row :global(button) {
    white-space: nowrap;
  }
  .draggable {
    cursor: grab;
  }
  .linked {
    cursor: pointer;
  }
  .linked:hover td {
    background: color-mix(in srgb, var(--color-text) 4%, transparent);
  }
  .sortbar {
    display: none;
  }
  /* Between card and wide table: the actions column stays at the right edge while the rest scrolls. */
  td.acts {
    position: sticky;
    right: 0;
    background: var(--color-surface-raised);
    box-shadow: -8px 0 8px -8px rgb(0 0 0 / 0.18);
  }
  @container dt (max-width: 880px) {
    td.acts {
      position: static;
      box-shadow: none;
      background: none;
    }
    .sortbar {
      display: flex;
      align-items: end;
      gap: var(--space-2);
      margin-bottom: var(--space-3);
    }
    .sortbar .field {
      flex: 1 1 auto;
      min-width: 0;
    }
    .sortbar select {
      width: 100%;
      min-width: 0;
    }
    .sortbar .dir {
      flex: none;
      width: var(--control-height);
      padding: 0;
    }
    .wrap {
      overflow: visible;
      background: none;
      box-shadow: none;
    }
    table,
    tbody {
      display: block;
    }
    thead {
      /* hidden visually, kept for assistive technology */
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
    thead tr {
      display: block;
    }
    tbody tr {
      display: block;
      margin-bottom: var(--space-3);
      padding: var(--space-1) var(--space-3);
      border-radius: var(--radius-l);
      background: var(--color-surface-raised);
      box-shadow: var(--shadow-1);
    }
    td {
      display: grid;
      grid-template-columns: minmax(5.5rem, 36%) minmax(0, 1fr);
      gap: var(--space-3);
      align-items: baseline;
      padding: var(--space-2) 0;
      overflow-wrap: anywhere;
    }
    td:first-child {
      border-top: 0;
    }
    td:empty {
      display: none;
    }
    td.cardcell {
      display: block;
      padding: var(--space-3) 0;
    }
    td.cardcell::before {
      content: none;
    }
    td::before {
      content: attr(data-label);
      font-size: var(--font-size-xs);
      font-weight: 650;
      letter-spacing: 0.04em;
      text-transform: uppercase;
      color: var(--color-text-muted);
      /* A long label breaks at a syllable, not after an arbitrary letter. */
      overflow-wrap: break-word;
      hyphens: auto;
    }
    td.acts {
      display: block;
      padding-block: var(--space-3);
    }
    td.acts::before {
      content: none;
    }
    .acts-row {
      justify-content: flex-start;
    }
    .acts-row :global(button),
    .acts-row :global(a.btn) {
      min-height: var(--control-height);
    }
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
</style>
