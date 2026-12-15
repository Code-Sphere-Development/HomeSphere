<script lang="ts">
  import { onMount } from 'svelte';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listRoles, listUsers, type AdminUser, type Role } from '$lib/admin/types';
  import {
    adminListApps,
    appInvalidField,
    createApp,
    deleteApp,
    setAppAccess,
    setAppOrder,
    updateApp,
    type AccessEntry,
    type AdminApp,
    type AppField,
    type AppInput
  } from '$lib/apps';
  import { ApiError } from '$lib/api';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import AccessEditor from '$lib/components/admin/AccessEditor.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import ActionMenu, { type MenuItem } from '$lib/components/admin/ActionMenu.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import SupervisorSection from '$lib/components/admin/SupervisorSection.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  type Row = AdminApp & { order: number };
  interface Form {
    id: string;
    name: string;
    icon: string;
    upstream_url: string;
    tls_skip_verify: boolean;
    open_mode: 'frame' | 'tab';
    mode: 'port' | 'hostname';
    port: string;
    hostname: string;
  }

  let apps = $state<AdminApp[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  // The table shows the API order; `order` is the position in it.
  const rows = $derived<Row[]>(apps.map((a, i) => ({ ...a, order: i + 1 })));

  async function loadApps() {
    try {
      apps = await adminListApps();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  onMount(async () => {
    try {
      [users, roles] = await Promise.all([listUsers(), listRoles()]);
    } catch (e) {
      loadError = errorMessage(e);
    }
    await loadApps();
    loaded = true;
  });

  const columns = [
    { key: 'order', label: t('admin.apps.order') },
    { key: 'name', label: t('admin.apps.name') },
    { key: 'status', label: t('admin.apps.status'), value: (a: Row) => t(`admin.apps.status_${a.status}`) },
    { key: 'kind', label: t('admin.apps.kind'), value: (a: Row) => t(`admin.apps.kinds.${a.kind}`) },
    { key: 'origin', label: t('admin.apps.address') },
    { key: 'mode', label: t('admin.apps.mode'), value: (a: Row) => t(a.hostname ? 'admin.apps.modes.hostname' : 'admin.apps.modes.port') },
    { key: 'where', label: t('admin.apps.port_or_host'), value: (a: Row) => a.hostname || (a.port ? String(a.port) : '') }
  ];

  async function move(i: number, delta: -1 | 1) {
    const ids = apps.map((a) => a.id);
    [ids[i], ids[i + delta]] = [ids[i + delta], ids[i]];
    if (await act.run(() => setAppOrder(ids))) await loadApps();
  }

  // --- create/edit dialog ---
  let form = $state<Form | null>(null);
  let fieldErrors = $state<Partial<Record<AppField, string>>>({});

  const openCreate = () => {
    act.error = '';
    fieldErrors = {};
    form = { id: '', name: '', icon: '', upstream_url: '', tls_skip_verify: false, open_mode: 'frame', mode: 'port', port: '', hostname: '' };
  };
  const openEdit = (a: Row) => {
    act.error = '';
    fieldErrors = {};
    form = {
      id: a.id,
      name: a.name,
      icon: a.icon,
      upstream_url: a.upstream_url,
      tls_skip_verify: a.tls_skip_verify,
      open_mode: a.open_mode,
      mode: a.hostname ? 'hostname' : 'port',
      port: a.port ? String(a.port) : '',
      hostname: a.hostname
    };
  };

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    fieldErrors = {};
    const port = f.mode === 'port' && f.port.trim() !== '' ? Number(f.port) : 0;
    if (f.mode === 'port' && f.port.trim() !== '' && !Number.isInteger(port)) {
      fieldErrors = { port: t('admin.apps.errors.port') };
      return;
    }
    if (f.id && f.mode === 'port' && port === 0 && apps.find((a) => a.id === f.id)?.hostname) {
      // Switching from hostname to port: an existing app gets no automatic port.
      fieldErrors = { port: t('admin.apps.errors.port_required') };
      return;
    }
    const body: AppInput = {
      name: f.name,
      icon: f.icon,
      upstream_url: f.upstream_url,
      tls_skip_verify: f.tls_skip_verify,
      open_mode: f.open_mode,
      port,
      hostname: f.mode === 'hostname' ? f.hostname : ''
    };
    let field: AppField | null = null;
    let conflict = false;
    const ok = await act.run(async () => {
      try {
        await (f.id ? updateApp(f.id, body) : createApp(body));
      } catch (err) {
        field = appInvalidField(err);
        conflict = err instanceof ApiError && err.code === 'conflict';
        throw err;
      }
    });
    if (ok) {
      form = null;
      await loadApps();
    } else if (field) {
      fieldErrors = { [field]: t(`admin.apps.errors.${field}`) };
      act.error = '';
    } else if (conflict) {
      act.error = t('admin.apps.errors.conflict');
    }
  }

  async function remove(a: Row) {
    if (await act.run(() => deleteApp(a.id))) await loadApps();
  }

  // --- access dialog ---
  let accessApp = $state<Row | null>(null);
  async function saveAccess(entries: AccessEntry[]) {
    const a = accessApp;
    if (!a) return;
    if (await act.run(() => setAppAccess(a.id, entries))) {
      accessApp = null;
      await loadApps();
    }
  }
</script>

<svelte:head><title>{t('admin.apps.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.apps.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.apps.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form && !accessApp}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} {rows} rowKey={(a) => a.id} defaultSort={{ key: 'order', dir: 'asc' }} caption={t('admin.apps.title')}>
    {#snippet cell(a, col, text)}
      {#if col.key === 'origin'}
        {#if a.origin}<a href={a.origin} target="_blank" rel="noopener noreferrer">{a.origin}</a>{:else}{t('admin.apps.no_origin')}{/if}
      {:else if col.key === 'where' && a.port_busy}
        {text} <strong class="error">{t('admin.apps.port_busy')}</strong>
      {:else}
        {text}
      {/if}
    {/snippet}
    {#snippet actions(a)}
      <button type="button" class="secondary" aria-label={t('admin.apps.move_up')} title={t('admin.apps.move_up')} disabled={a.order === 1 || act.busy} onclick={() => move(a.order - 1, -1)}>↑</button>
      <button type="button" class="secondary" aria-label={t('admin.apps.move_down')} title={t('admin.apps.move_down')} disabled={a.order === rows.length || act.busy} onclick={() => move(a.order - 1, 1)}>↓</button>
      <button type="button" class="secondary" onclick={() => openEdit(a)}>{t('admin.edit')}</button>
      <ActionMenu
        name={a.name}
        items={[
          { label: t('admin.apps.edit_access'), onclick: () => ((act.error = ''), (accessApp = a)) },
          ...(a.kind === 'installed'
            ? []
            : [{ label: t('admin.delete'), danger: true, onclick: () => confirm.ask(t('admin.apps.confirm_delete', { name: a.name }), () => remove(a), t('admin.delete')) }])
        ]}
      />
      {#if a.kind === 'installed'}<span class="meta">{t('admin.apps.remove_via_supervisor')}</span>{/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<SupervisorSection onchange={loadApps} />

{#if form}
  <Dialog title={form.id ? t('admin.apps.edit') : t('admin.apps.create_title')} oncancel={() => (form = null)}>
    <form onsubmit={save} novalidate>
      <label class="field">
        <span>{t('admin.apps.name')}</span>
        <input bind:value={form.name} required aria-invalid={fieldErrors.name ? 'true' : undefined} />
        {#if fieldErrors.name}<span class="error" role="alert">{fieldErrors.name}</span>{/if}
      </label>
      <label class="field">
        <span>{t('admin.apps.icon')}</span>
        <input bind:value={form.icon} autocomplete="off" aria-invalid={fieldErrors.icon ? 'true' : undefined} />
        {#if fieldErrors.icon}<span class="error" role="alert">{fieldErrors.icon}</span>{/if}
      </label>
      <label class="field">
        <span>{t('admin.apps.upstream_url')}</span>
        <input bind:value={form.upstream_url} required autocomplete="off" inputmode="url" aria-invalid={fieldErrors.upstream_url ? 'true' : undefined} />
        <span class="meta">{t('admin.apps.upstream_hint')}</span>
        {#if fieldErrors.upstream_url}<span class="error" role="alert">{fieldErrors.upstream_url}</span>{/if}
      </label>
      <label class="field inline"><input type="checkbox" bind:checked={form.tls_skip_verify} /> {t('admin.apps.tls_skip_verify')}</label>
      <label class="field">
        <span>{t('admin.apps.open_mode')}</span>
        <select bind:value={form.open_mode}>
          <option value="frame">{t('admin.apps.open_frame')}</option>
          <option value="tab">{t('admin.apps.open_tab')}</option>
        </select>
        {#if fieldErrors.open_mode}<span class="error" role="alert">{fieldErrors.open_mode}</span>{/if}
      </label>
      <label class="field">
        <span>{t('admin.apps.mode')}</span>
        <select bind:value={form.mode}>
          <option value="port">{t('admin.apps.modes.port')}</option>
          <option value="hostname">{t('admin.apps.modes.hostname')}</option>
        </select>
      </label>
      {#if form.mode === 'port'}
        <label class="field">
          <span>{t('admin.apps.port')}</span>
          <input bind:value={form.port} inputmode="numeric" autocomplete="off" aria-invalid={fieldErrors.port ? 'true' : undefined} />
          <span class="meta">{t('admin.apps.port_hint')}</span>
          {#if fieldErrors.port}<span class="error" role="alert">{fieldErrors.port}</span>{/if}
        </label>
      {:else}
        <label class="field">
          <span>{t('admin.apps.hostname')}</span>
          <input bind:value={form.hostname} autocomplete="off" aria-invalid={fieldErrors.hostname ? 'true' : undefined} />
          <span class="meta">{t('admin.apps.hostname_hint')}</span>
          {#if fieldErrors.hostname}<span class="error" role="alert">{fieldErrors.hostname}</span>{/if}
        </label>
      {/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if accessApp}
  <Dialog title={t('admin.apps.access_title', { name: accessApp.name })} oncancel={() => (accessApp = null)}>
    <AccessEditor entries={accessApp.access} {users} {roles} onsave={saveAccess} oncancel={() => (accessApp = null)} busy={act.busy} error={act.error} />
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
