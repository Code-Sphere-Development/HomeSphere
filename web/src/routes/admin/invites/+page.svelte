<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listRoles, type Role } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import OneTimeSecret from '$lib/components/admin/OneTimeSecret.svelte';
  import RoleChoices from '$lib/components/admin/RoleChoices.svelte';

  interface Invite {
    id: string;
    role_ids: string[];
    created_at: string;
    expires_at: string;
    used_at: string | null;
  }

  let invites = $state<Invite[]>([]);
  let roles = $state<Role[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let url = $state<string | null>(null); // shown once, never persisted
  let form = $state<null | { role_ids: string[]; hours: number }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  onDestroy(() => (url = null));

  async function load() {
    try {
      [invites, roles] = await Promise.all([request<{ invites: Invite[] }>('GET', '/admin/invites').then((r) => r.invites), listRoles()]);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const fmt = (s: string | null) => (s ? formatDate(new Date(s)) : '');
  const roleNames = (i: Invite) => i.role_ids.map((id) => roles.find((r) => r.id === id)?.name ?? id).join(', ');
  const stateText = (i: Invite) => (i.used_at ? t('admin.invites.used') : new Date(i.expires_at) < new Date() ? t('admin.invites.expired') : t('admin.invites.open'));

  const columns = [
    { key: 'created', label: t('admin.invites.created'), sortable: true, value: (i: Invite) => fmt(i.created_at), sortValue: (i: Invite) => Date.parse(i.created_at) },
    { key: 'roles', label: t('admin.users.roles'), value: roleNames },
    { key: 'expires', label: t('admin.invites.expires'), sortable: true, value: (i: Invite) => fmt(i.expires_at), sortValue: (i: Invite) => Date.parse(i.expires_at) },
    { key: 'state', label: t('admin.invites.state'), sortable: true, value: stateText }
  ];

  async function create(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    let link = '';
    const ok = await act.run(async () => {
      const res = await request<{ url: string }>('POST', '/admin/invites', { role_ids: f.role_ids, expires_in_hours: f.hours });
      link = res.url;
    });
    if (ok) {
      form = null;
      url = link;
      await load();
    }
  }
  async function remove(i: Invite) {
    if (await act.run(() => request('DELETE', `/admin/invites/${encodeURIComponent(i.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.invites.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.invites.title')}</h1>
  <div class="actions"><button type="button" onclick={() => ((act.error = ''), (form = { role_ids: [], hours: 72 }))}>{t('admin.invites.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={invites} rowKey={(i) => i.id} defaultSort={{ key: 'created', dir: 'desc' }} caption={t('admin.invites.title')} emptyTitle={t('admin.invites.empty_title')} empty={t('admin.invites.empty')}>
    {#snippet actions(i)}
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.invites.confirm_delete'), () => remove(i), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={t('admin.invites.create')} oncancel={() => (form = null)}>
    <form onsubmit={create}>
      <RoleChoices {roles} bind:selected={form.role_ids} />
      <label class="field">
        <span>{t('admin.invites.valid_hours')}</span>
        <input type="number" min="1" max="720" step="1" bind:value={form.hours} required />
      </label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('admin.invites.create_submit')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if url !== null}
  <OneTimeSecret title={t('admin.invites.secret_title')} hint={t('admin.invites.secret_hint')} secret={url} onclose={() => (url = null)} />
{/if}

<ConfirmHost c={confirm} />
