<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { formatEntryText, sourceName, type LogEntry } from '$lib/admin/applog';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import FilterBar from '$lib/components/admin/FilterBar.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import type { FilterChip } from '$lib/admin/table';

  const PAGE = 50;
  let entries = $state<LogEntry[]>([]);
  let next = $state('');
  let dropped = $state(0);
  let loaded = $state(false);
  let error = $state('');
  let level = $state('');
  // '', 'core', 'web', 'plugin' (any plugin) or 'plugin:<id>'.
  let source = $state('');
  let plugins = $state<string[]>([]);
  let open = $state<LogEntry | null>(null);
  let copied = $state<'' | 'ok' | 'failed'>('');
  const confirm = new Confirmer();

  function query(cursor: string): string {
    const q = new URLSearchParams({ limit: String(PAGE) });
    if (level) q.set('level', level);
    if (source.startsWith('plugin:')) {
      q.set('source', 'plugin');
      q.set('plugin_id', source.slice('plugin:'.length));
    } else if (source) {
      q.set('source', source);
    }
    if (cursor) q.set('cursor', cursor);
    return q.toString();
  }

  async function load(more = false) {
    try {
      const res = await request<{ entries: LogEntry[]; next_cursor: string; dropped: number }>('GET', `/admin/logs?${query(more ? next : '')}`);
      entries = more ? [...entries, ...res.entries] : res.entries;
      next = res.next_cursor;
      dropped = res.dropped;
      // The plugin filter offers the plugins seen so far.
      plugins = [...new Set([...plugins, ...res.entries.filter((e) => e.source === 'plugin').map((e) => e.plugin_id)])].sort();
      error = '';
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
  }
  onMount(() => load());

  async function clear() {
    try {
      await request('DELETE', '/admin/logs');
      open = null;
      await load();
    } catch (e) {
      error = errorMessage(e);
    }
  }

  async function copy(e: LogEntry) {
    try {
      await navigator.clipboard.writeText(formatEntryText(e));
      copied = 'ok';
    } catch {
      copied = 'failed';
    }
  }
  function show(e: LogEntry) {
    copied = '';
    open = e;
  }

  const sourceLabel = (s: string) => t(`admin.logs.sources.${s}`);
  const sourceText = (e: LogEntry) => sourceName(e, sourceLabel);
  const when = (ts: string) => formatDate(new Date(ts), { dateStyle: 'short', timeStyle: 'medium' });
  const attrsText = (e: LogEntry) => (e.attrs && Object.keys(e.attrs).length > 0 ? JSON.stringify(e.attrs, null, 2) : '');

  const chips = $derived.by((): FilterChip[] => {
    const out: FilterChip[] = [];
    const drop = (fn: () => void) => () => (fn(), void load());
    if (level) out.push({ key: 'level', label: `${t('admin.logs.level')}: ${t(`admin.logs.levels.${level}`)}`, remove: drop(() => (level = '')) });
    if (source) {
      const name = source === 'plugin' ? t('admin.logs.plugin') : source.startsWith('plugin:') ? source.slice('plugin:'.length) : sourceLabel(source);
      out.push({ key: 'source', label: `${t('admin.logs.source')}: ${name}`, remove: drop(() => (source = '')) });
    }
    return out;
  });
  function resetFilters() {
    level = source = '';
    void load();
  }

  const columns = [
    { key: 'ts', label: t('admin.logs.time'), sortable: true, value: (e: LogEntry) => when(e.last_ts), sortValue: (e: LogEntry) => Date.parse(e.last_ts) },
    { key: 'level', label: t('admin.logs.level'), sortable: true, value: (e: LogEntry) => t(`admin.logs.levels.${e.level}`) },
    { key: 'source', label: t('admin.logs.source'), sortable: true, value: sourceText },
    { key: 'message', label: t('admin.logs.message'), sortable: true, value: (e: LogEntry) => e.message },
    { key: 'count', label: t('admin.logs.count'), sortable: true, value: (e: LogEntry) => e.count }
  ];
</script>

<svelte:head><title>{t('admin.logs.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.logs.title')}</h1>
<p class="meta">{t('admin.logs.intro')}</p>
{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if dropped > 0}<p class="meta" role="status">{t('admin.logs.dropped', { n: dropped })}</p>{/if}

<FilterBar {chips} onreset={resetFilters} id="logs-filters">
  <label class="field">
    <span>{t('admin.logs.level')}</span>
    <select bind:value={level} onchange={() => load()}>
      <option value="">{t('admin.logs.all_levels')}</option>
      <option value="warn">{t('admin.logs.levels.warn')}</option>
      <option value="error">{t('admin.logs.levels.error')}</option>
    </select>
  </label>
  <label class="field">
    <span>{t('admin.logs.source')}</span>
    <select bind:value={source} onchange={() => load()}>
      <option value="">{t('admin.logs.all_sources')}</option>
      <option value="core">{t('admin.logs.sources.core')}</option>
      <option value="web">{t('admin.logs.sources.web')}</option>
      <option value="plugin">{t('admin.logs.plugin')}</option>
      {#each plugins as id (id)}<option value={`plugin:${id}`}>{id}</option>{/each}
    </select>
  </label>
</FilterBar>

<p class="actions">
  <button type="button" class="danger" disabled={entries.length === 0} onclick={() => confirm.ask(t('admin.logs.confirm_clear'), clear, t('admin.logs.clear'))}>{t('admin.logs.clear')}</button>
</p>

{#if loaded}
  <DataTable
    {columns}
    rows={entries}
    rowKey={(e) => String(e.id)}
    defaultSort={{ key: 'ts', dir: 'desc' }}
    caption={t('admin.logs.title')}
    empty={t('admin.logs.empty')}
    hasMore={next !== ''}
    onmore={() => load(true)}
  >
    {#snippet cell(e, col, text)}
      {#if col.key === 'level'}
        <span class="level {e.level}">{text}</span>
      {:else if col.key === 'message'}
        <button type="button" class="link msg" title={t('admin.logs.open')} onclick={() => show(e)}>{text}</button>
      {:else}{text}{/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if open}
  {@const e = open}
  <Dialog title={t('admin.logs.title')} oncancel={() => (open = null)} wide closable backdropCancel>
    <dl>
      <dt>{t('admin.logs.time')}</dt><dd>{when(e.last_ts)}</dd>
      <dt>{t('admin.logs.first_time')}</dt><dd>{when(e.first_ts)}</dd>
      <dt>{t('admin.logs.level')}</dt><dd><span class="level {e.level}">{t(`admin.logs.levels.${e.level}`)}</span></dd>
      <dt>{t('admin.logs.source')}</dt><dd>{sourceText(e)}</dd>
      {#if e.source === 'web'}<dt></dt><dd class="meta">{t('admin.logs.web_unverified')}</dd>{/if}
      <dt>{t('admin.logs.count')}</dt><dd>{e.count}</dd>
      <dt>{t('admin.logs.message')}</dt><dd class="text">{e.message}</dd>
      {#if attrsText(e)}<dt>{t('admin.logs.attrs')}</dt><dd><pre>{attrsText(e)}</pre></dd>{/if}
    </dl>
    {#snippet footer()}
      {#if copied === 'ok'}<span class="meta" role="status">{t('admin.logs.copied')}</span>{:else if copied === 'failed'}<span class="error" role="alert">{t('admin.logs.copy_failed')}</span>{/if}
      <button type="button" onclick={() => copy(e)}>{t('admin.logs.copy')}</button>
    {/snippet}
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .msg {
    max-width: 36rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    text-align: left;
    display: block;
  }
  .level {
    padding: 0.1rem 0.5rem;
    border-radius: 999px;
    font-size: 0.8rem;
    border: 1px solid currentColor;
    /* In the phone card the cell is a grid: the badge keeps its own width. */
    justify-self: start;
  }
  .level.error {
    color: var(--color-problem);
  }
  .level.warn {
    color: var(--color-warn);
  }
  dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.4rem 1rem;
    margin: 0;
  }
  dt {
    font-weight: 600;
  }
  dd {
    margin: 0;
    min-width: 0;
  }
  .text {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  pre {
    margin: 0;
    overflow-x: auto;
    font-size: 0.8rem;
  }
</style>
