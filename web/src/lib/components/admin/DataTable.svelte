<script lang="ts" generics="R">
  import type { Snippet } from 'svelte';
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
          <th scope="col" aria-sort={sort.key === col.key ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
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
        <tr
          draggable={reorderable}
          class:draggable={reorderable}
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
          {#if actions}<td class="acts">{@render actions(row)}</td>{/if}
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
  .wrap {
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.92rem;
  }
  th,
  td {
    text-align: left;
    padding: 0.45rem 0.6rem;
    border-bottom: 1px solid var(--color-border);
    vertical-align: top;
  }
  th {
    font-weight: 600;
    white-space: nowrap;
  }
  .head {
    color: var(--color-text);
    text-decoration: none;
    padding: 0;
    font-weight: 600;
  }
  .acts {
    white-space: nowrap;
    text-align: right;
  }
  .draggable {
    cursor: grab;
  }
  .search {
    max-width: 20rem;
    margin-bottom: 0.6rem;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
</style>
