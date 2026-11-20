<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listRoles, listUsers, type AdminUser, type Role } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import type { Dashboard } from '$lib/dashboards';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  interface AccessEntry {
    user_id?: string;
    role_id?: string;
    allowed: boolean;
  }
  type Row = Dashboard & { access: AccessEntry[] };
  interface Template {
    id: string;
    title: string;
    available: boolean;
    exists: boolean;
  }

  let rows = $state<Row[]>([]);
  let templates = $state<Template[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [d, tpl, u, r] = await Promise.all([
        request<{ dashboards: Row[] }>('GET', '/admin/dashboards'),
        request<{ templates: Template[] }>('GET', '/dashboards/templates'),
        listUsers(),
        listRoles()
      ]);
      rows = d.dashboards;
      templates = tpl.templates;
      users = u;
      roles = r;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const subjectName = (e: AccessEntry) =>
    e.user_id ? (users.find((u) => u.id === e.user_id)?.display_name ?? e.user_id) : t('admin.effective.role', { name: roles.find((r) => r.id === e.role_id)?.name ?? e.role_id ?? '' });
  const accessText = (d: Row) =>
    d.access.length === 0 ? t('admin.dashboards.admins_only') : d.access.map((e) => `${e.allowed ? '+' : '−'} ${subjectName(e)}`).join(', ');

  const columns = [
    { key: 'position', label: t('admin.dashboards.position'), sortable: true },
    { key: 'title', label: t('admin.dashboards.name'), sortable: true },
    { key: 'slug', label: t('admin.dashboards.slug'), sortable: true },
    { key: 'template', label: t('admin.dashboards.template'), sortable: true, value: (d: Row) => d.template ?? '' },
    { key: 'sidebar', label: t('admin.dashboards.sidebar'), value: (d: Row) => (d.show_in_sidebar ? t('admin.yes') : t('admin.no')) },
    { key: 'access', label: t('admin.dashboards.access'), value: accessText }
  ];

  let form = $state<null | { id: string; title: string; slug: string; icon: string; nav_icon: string; position: number; show_in_sidebar: boolean; template: string }>(null);
  let accessForm = $state<null | { id: string; title: string; entries: AccessEntry[]; subject: string; allowed: boolean }>(null);

  const openCreate = () => {
    act.error = '';
    const next = rows.reduce((m, d) => Math.max(m, d.position), 0) + 1;
    form = { id: '', title: '', slug: '', icon: '', nav_icon: '', position: next, show_in_sidebar: true, template: '' };
  };
  const openEdit = (d: Row) => {
    act.error = '';
    form = { id: d.id, title: d.title, slug: d.slug, icon: d.icon, nav_icon: d.nav_icon ?? '', position: d.position, show_in_sidebar: d.show_in_sidebar, template: d.template ?? '' };
  };

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/dashboards/${encodeURIComponent(f.id)}`, {
            title: f.title,
            slug: f.slug,
            icon: f.icon,
            nav_icon: f.nav_icon,
            position: f.position,
            show_in_sidebar: f.show_in_sidebar
          })
        : request('POST', '/admin/dashboards', {
            title: f.title,
            slug: f.slug,
            icon: f.icon,
            nav_icon: f.nav_icon,
            position: f.position,
            show_in_sidebar: f.show_in_sidebar,
            template: f.template
          })
    );
    if (ok) {
      form = null;
      await load();
    }
  }
  async function remove(d: Row) {
    if (await act.run(() => request('DELETE', `/admin/dashboards/${encodeURIComponent(d.id)}`))) await load();
  }

  async function saveAccess(e: Event) {
    e.preventDefault();
    const f = accessForm;
    if (!f) return;
    if (await act.run(() => request('PUT', `/admin/dashboards/${encodeURIComponent(f.id)}/access`, f.entries))) {
      accessForm = null;
      await load();
    }
  }
  function addEntry() {
    const f = accessForm;
    if (!f || !f.subject) return;
    const [kind, id] = f.subject.split(':');
    const entry: AccessEntry = kind === 'user' ? { user_id: id, allowed: f.allowed } : { role_id: id, allowed: f.allowed };
    const same = (x: AccessEntry) => x.user_id === entry.user_id && x.role_id === entry.role_id;
    f.entries = [...f.entries.filter((x) => !same(x)), entry];
    f.subject = '';
  }
  const availableTemplates = $derived(templates.filter((x) => x.available && !x.exists));
</script>

<svelte:head><title>{t('admin.dashboards.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.dashboards.title')}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form && !accessForm}<p class="error" role="alert">{act.error}</p>{/if}
<div class="actions"><button type="button" onclick={openCreate}>{t('admin.dashboards.create')}</button></div>

{#if loaded}
  <DataTable {columns} {rows} rowKey={(d) => d.id} defaultSort={{ key: 'position', dir: 'asc' }} caption={t('admin.dashboards.title')}>
    {#snippet actions(d)}
      <button type="button" class="secondary" onclick={() => openEdit(d)}>{t('admin.edit')}</button>
      <button type="button" class="secondary" onclick={() => ((act.error = ''), (accessForm = { id: d.id, title: d.title, entries: d.access.map((e) => ({ ...e })), subject: '', allowed: true }))}>{t('admin.dashboards.edit_access')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.dashboards.confirm_delete', { name: d.title }), () => remove(d), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.dashboards.edit') : t('admin.dashboards.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      {#if form.id === '' && availableTemplates.length > 0}
        <label class="field">
          <span>{t('admin.dashboards.template')}</span>
          <select bind:value={form.template}>
            <option value="">{t('admin.dashboards.blank')}</option>
            {#each availableTemplates as tpl (tpl.id)}<option value={tpl.id}>{tpl.title}</option>{/each}
          </select>
        </label>
      {/if}
      <label class="field"><span>{t('admin.dashboards.name')}</span><input bind:value={form.title} required /></label>
      <label class="field"><span>{t('admin.dashboards.slug')}</span><input bind:value={form.slug} autocomplete="off" /></label>
      <label class="field"><span>{t('admin.dashboards.icon')}</span><input bind:value={form.icon} autocomplete="off" /></label>
      <label class="field"><span>{t('admin.dashboards.nav_icon')}</span><input bind:value={form.nav_icon} autocomplete="off" /></label>
      <label class="field"><span>{t('admin.dashboards.position')}</span><input type="number" bind:value={form.position} /></label>
      <label class="field inline"><input type="checkbox" bind:checked={form.show_in_sidebar} /> {t('admin.dashboards.sidebar')}</label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if accessForm}
  <Dialog title={t('admin.dashboards.access_title', { name: accessForm.title })} oncancel={() => (accessForm = null)}>
    <form onsubmit={saveAccess}>
      <p class="meta">{t('admin.dashboards.access_hint')}</p>
      <ul class="entries">
        {#each accessForm.entries as e, i (`${e.user_id ?? ''}/${e.role_id ?? ''}`)}
          <li class="row">
            <span>{subjectName(e)}</span>
            <strong>{e.allowed ? t('admin.dashboards.allowed') : t('admin.dashboards.denied')}</strong>
            <button type="button" class="secondary" onclick={() => accessForm && (accessForm.entries = accessForm.entries.filter((_, j) => j !== i))}>{t('admin.delete')}</button>
          </li>
        {/each}
      </ul>
      <div class="row">
        <label class="field">
          <span>{t('admin.grants.subject')}</span>
          <select bind:value={accessForm.subject}>
            <option value=""></option>
            {#each users as u (u.id)}<option value={`user:${u.id}`}>{u.display_name}</option>{/each}
            {#each roles as r (r.id)}<option value={`role:${r.id}`}>{t('admin.effective.role', { name: r.name })}</option>{/each}
          </select>
        </label>
        <label class="field">
          <span>{t('admin.dashboards.decision')}</span>
          <select bind:value={accessForm.allowed}>
            <option value={true}>{t('admin.dashboards.allowed')}</option>
            <option value={false}>{t('admin.dashboards.denied')}</option>
          </select>
        </label>
        <button type="button" class="secondary" onclick={addEntry}>{t('admin.add')}</button>
      </div>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (accessForm = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .entries {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.3rem;
  }
</style>
