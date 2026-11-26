<script lang="ts" generics="R">
  import type { Snippet } from 'svelte';
  import { goto } from '$app/navigation';
  import { locale, t } from '$lib/i18n';

  import type { Column, Sort } from '$lib/admin/table';

  let {
    columns,
    rows,
    rowKey,
    defaultSort,
    caption,
    searchable = false,
    cell,
    actions,
    hasMore = false,
    onmore,
    onreorder,
    rowHref,
    empty
  }: {
    columns: Column<R>[];
    rows: R[];
    rowKey: (row: R) => string;
    /** Mandatory: no table shows rows in an implicit order. */
    defaultSort: Sort;
    caption: string;
    searchable?: boolean;
    /** Custom cell content; `text` is the plain value. */
    cell?: Snippet<[R, Column<R>, string]>;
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
    empty?: string;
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

{#if searchable}
  <label class="field search">
    <span>{t('common.search')}</span>
    <input type="search" bind:value={query} />
  </label>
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
          {#each columns as col (col.key)}
            <td>
              {#if cell}{@render cell(row, col, text(valueOf(row, col)))}{:else}{text(valueOf(row, col))}{/if}
            </td>
          {/each}
          {#if actions}<td class="acts"><div class="acts-row">{@render actions(row)}</div></td>{/if}
        </tr>
      {/each}
    </tbody>
  </table>
</div>
{#if shown.length === 0}
  <p class="meta">{empty ?? t('admin.table.empty')}</p>
{/if}
{#if hasMore}
  <div class="actions"><button type="button" class="secondary" onclick={() => onmore?.()}>{t('admin.table.more')}</button></div>
{/if}

<style>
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
  .search {
    max-width: 20rem;
    margin-bottom: var(--space-4); /* as a filter bar (.filters) */
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
</style>
