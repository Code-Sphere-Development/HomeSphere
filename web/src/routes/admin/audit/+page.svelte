<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { fromLocalInput, label, labelAny } from '$lib/admin/format';
  import { listUsers, type AdminUser } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import DataTable from '$lib/components/admin/DataTable.svelte';

  interface Entry {
    id: string;
    ts: string;
    actor_kind: string;
    actor_id: string;
    actor_name: string;
    action: string;
    target_kind: string;
    target_id: string;
    target_name: string;
    details: unknown;
    result: string;
    security_relevant: boolean;
  }

  const PAGE = 50;
  let entries = $state<Entry[]>([]);
  let next = $state('');
  let users = $state<AdminUser[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let actor = $state('');
  let target = $state('');
  let securityOnly = $state(false);
  let from = $state('');
  let to = $state('');

  function query(cursor: string): string {
    const q = new URLSearchParams({ limit: String(PAGE) });
    if (actor) q.set('actor_id', actor);
    if (target.trim()) q.set('target_id', target.trim());
    if (securityOnly) q.set('security_only', 'true');
    const f = fromLocalInput(from);
    const e = fromLocalInput(to);
    if (f) q.set('from', f);
    if (e) q.set('to', e);
    if (cursor) q.set('cursor', cursor);
    return q.toString();
  }

  /** Loads a page; the first one replaces the list, later ones (cursor) extend it. */
  async function load(more = false) {
    try {
      const res = await request<{ entries: Entry[]; next_cursor: string }>('GET', `/admin/audit?${query(more ? next : '')}`);
      entries = more ? [...entries, ...res.entries] : res.entries;
      next = res.next_cursor;
      error = '';
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
  }
  onMount(async () => {
    try {
      users = await listUsers();
    } catch {
      // the filter just offers no names
    }
    await load();
  });

  const details = (e: Entry) => (e.details === null || e.details === undefined ? '' : JSON.stringify(e.details, null, 2));

  const columns = [
    { key: 'ts', label: t('admin.audit.time'), sortable: true, value: (e: Entry) => formatDate(new Date(e.ts), { dateStyle: 'short', timeStyle: 'medium' }), sortValue: (e: Entry) => Date.parse(e.ts) },
    { key: 'actor', label: t('admin.audit.actor'), sortable: true, value: (e: Entry) => e.actor_name || e.actor_id },
    { key: 'action', label: t('admin.audit.action'), sortable: true, value: (e: Entry) => label('admin.audit.actions', e.action) },
    { key: 'target', label: t('admin.audit.target'), sortable: true, value: (e: Entry) => [e.target_kind, e.target_name || e.target_id].filter(Boolean).join(': ') },
    { key: 'result', label: t('admin.audit.result'), sortable: true, value: (e: Entry) => labelAny(['admin.audit.results', 'errors'], e.result) },
    { key: 'security', label: t('admin.audit.security'), sortable: true, value: (e: Entry) => (e.security_relevant ? t('admin.yes') : '') },
    { key: 'details', label: t('admin.audit.details'), value: details }
  ];
</script>

<svelte:head><title>{t('admin.audit.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.audit.title')}</h1>
{#if error}<p class="error" role="alert">{error}</p>{/if}

<form class="filters" onsubmit={(e) => (e.preventDefault(), load())}>
  <label class="field">
    <span>{t('admin.audit.actor')}</span>
    <select bind:value={actor}>
      <option value="">{t('admin.all')}</option>
      {#each users as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
    </select>
  </label>
  <label class="field"><span>{t('admin.audit.target_id')}</span><input bind:value={target} autocomplete="off" /></label>
  <label class="field"><span>{t('admin.audit.from')}</span><input type="datetime-local" bind:value={from} /></label>
  <label class="field"><span>{t('admin.audit.to')}</span><input type="datetime-local" bind:value={to} /></label>
  <label class="field inline"><input type="checkbox" bind:checked={securityOnly} /> {t('admin.audit.security_only')}</label>
  <div class="actions"><button type="submit">{t('admin.audit.apply')}</button></div>
</form>

{#if loaded}
  <DataTable
    {columns}
    rows={entries}
    rowKey={(e) => e.id}
    defaultSort={{ key: 'ts', dir: 'desc' }}
    caption={t('admin.audit.title')}
    hasMore={next !== ''}
    onmore={() => load(true)}
  >
    {#snippet cell(e, col, text)}
      {#if col.key === 'details'}
        {#if text}<details><summary>{t('admin.audit.show')}</summary><pre>{text}</pre></details>{/if}
      {:else}{text}{/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .filters {
    grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
    align-items: end;
    margin-bottom: 1rem;
  }
  pre {
    margin: 0.3rem 0 0;
    max-width: 28rem;
    overflow-x: auto;
    font-size: 0.8rem;
  }
</style>
