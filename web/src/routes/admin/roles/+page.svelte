<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listRoles, type Grant, type Role } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  let roles = $state<Role[]>([]);
  let rights = $state<Record<string, number> | null>(null); // role ID → number of its grants; null: unknown
  let rightsError = $state('');
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; name: string; require_2fa: boolean }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      roles = await listRoles();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    // The counts from one list of all grants; without it the roles still show.
    try {
      const counts: Record<string, number> = {};
      for (const g of (await request<{ grants: Grant[] }>('GET', '/admin/grants')).grants) if (g.role_id) counts[g.role_id] = (counts[g.role_id] ?? 0) + 1;
      rights = counts;
      rightsError = '';
    } catch (e) {
      rights = null;
      rightsError = t('admin.roles.rights_unknown', { error: errorMessage(e) });
    }
    loaded = true;
  }
  onMount(load);

  const columns = [
    { key: 'name', label: t('admin.roles.name'), sortable: true },
    { key: 'require_2fa', label: t('admin.roles.require_2fa'), sortable: true, value: (r: Role) => (r.require_2fa ? t('admin.yes') : t('admin.no')) },
    { key: 'rights', label: t('admin.roles.rights'), sortable: true, value: (r: Role) => (rights ? (rights[r.id] ?? 0) : '–') }
  ];
  const href = (r: Role) => `/admin/roles/${encodeURIComponent(r.id)}`;

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const body = { name: f.name, require_2fa: f.require_2fa };
    const ok = await act.run(() =>
      f.id ? request('PATCH', `/admin/roles/${encodeURIComponent(f.id)}`, body) : request('POST', '/admin/roles', body)
    );
    if (ok) {
      form = null;
      await load();
    }
  }

  async function remove(r: Role) {
    if (await act.run(() => request('DELETE', `/admin/roles/${encodeURIComponent(r.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.roles.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.roles.title')}</h1>
  <div class="actions">
    <button type="button" onclick={() => ((act.error = ''), (form = { id: '', name: '', require_2fa: false }))}>{t('admin.roles.create')}</button>
  </div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if rightsError && !loadError}<p class="error" role="alert">{rightsError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={roles} rowKey={(r) => r.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.roles.title')} rowHref={href}>
    {#snippet cell(r, col, text)}
      {#if col.key === 'name'}<a href={href(r)}>{text}</a>{:else}{text}{/if}
    {/snippet}
    {#snippet actions(r)}
      <button type="button" class="secondary" onclick={() => ((act.error = ''), (form = { id: r.id, name: r.name, require_2fa: r.require_2fa }))}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.roles.confirm_delete', { name: r.name }), () => remove(r), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.roles.edit') : t('admin.roles.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.roles.name')}</span><input bind:value={form.name} required /></label>
      <label class="field inline"><input type="checkbox" bind:checked={form.require_2fa} /> {t('admin.roles.require_2fa')}</label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
