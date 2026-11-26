<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listRoles, listUsers, type AdminUser, type Role } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { credentialsErrorMessage, errorMessage } from '$lib/errors';
  import { app } from '$lib/stores/app';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import RoleChoices from '$lib/components/admin/RoleChoices.svelte';

  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act(); // the actions of the list
  const formAct = new Act(credentialsErrorMessage); // the form has username and password
  const confirm = new Confirmer();

  async function load() {
    try {
      [users, roles] = await Promise.all([listUsers(), listRoles()]);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const roleNames = (u: AdminUser) =>
    u.role_ids
      .map((id) => roles.find((r) => r.id === id)?.name ?? '')
      .filter(Boolean)
      .sort((a, b) => a.localeCompare(b))
      .join(', ');

  const columns = [
    { key: 'display_name', label: t('common.display_name'), sortable: true },
    { key: 'username', label: t('common.username'), sortable: true },
    { key: 'kind', label: t('admin.users.kind'), sortable: true, value: (u: AdminUser) => t(`admin.users.kinds.${u.kind}`) },
    { key: 'roles', label: t('admin.users.roles'), value: roleNames },
    { key: 'status', label: t('admin.users.status'), value: (u: AdminUser) => status(u) }
  ];

  function status(u: AdminUser): string {
    const s: string[] = [];
    if (u.is_admin) s.push(t('admin.users.admin'));
    if (u.disabled) s.push(t('admin.users.disabled'));
    if (u.locked_until) s.push(t('admin.users.locked', { time: formatDate(new Date(u.locked_until)) }));
    if (u.kind === 'person') s.push(u.totp_enrolled ? t('admin.users.totp_on') : t('admin.users.totp_off'));
    return s.join(' · ');
  }

  // The form: create (id === '') or edit.
  let form = $state<null | {
    id: string;
    username: string;
    display_name: string;
    kind: string;
    locale: string;
    password: string;
    is_admin: boolean;
    disabled: boolean;
    role_ids: string[];
  }>(null);

  const openCreate = () => {
    formAct.error = '';
    form = { id: '', username: '', display_name: '', kind: 'person', locale: 'de', password: '', is_admin: false, disabled: false, role_ids: [] };
  };
  const openEdit = (u: AdminUser) => {
    formAct.error = '';
    form = { id: u.id, username: u.username, display_name: u.display_name, kind: u.kind, locale: u.locale || 'de', password: '', is_admin: u.is_admin, disabled: u.disabled, role_ids: [...u.role_ids] };
  };

  function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const before = users.find((u) => u.id === f.id);
    const demote = before && before.is_admin && !f.is_admin;
    const disable = before && !before.disabled && f.disabled;
    if (!demote && !disable) {
      void doSave(f);
      return;
    }
    // Taking away administrator rights or disabling an account: confirm first.
    const self = f.id === $app.me?.id;
    const what = demote ? t('admin.users.confirm_demote', { name: f.display_name }) : t('admin.users.confirm_disable', { name: f.display_name });
    confirm.ask(self ? `${what} ${t('admin.users.confirm_self')}` : what, () => doSave(f), t('common.save'));
  }

  async function doSave(f: NonNullable<typeof form>) {
    const ok = await formAct.run(async () => {
      const person = f.kind === 'person';
      if (f.id === '') {
        await request('POST', '/admin/users', {
          username: f.username,
          display_name: f.display_name,
          kind: f.kind,
          locale: f.locale,
          ...(person ? { password: f.password, is_admin: f.is_admin } : {}),
          role_ids: f.role_ids
        });
      } else {
        await request('PATCH', `/admin/users/${encodeURIComponent(f.id)}`, {
          username: f.username,
          display_name: f.display_name,
          locale: f.locale,
          ...(person ? { is_admin: f.is_admin } : {}),
          disabled: f.disabled,
          role_ids: f.role_ids,
          ...(person && f.password ? { password: f.password } : {})
        });
      }
    });
    if (ok) {
      form = null;
      await load();
    }
  }

  const call = (method: string, u: AdminUser, suffix: string) => async () => {
    if (await act.run(() => request(method, `/admin/users/${encodeURIComponent(u.id)}${suffix}`))) await load();
  };
</script>

<svelte:head><title>{t('admin.users.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.users.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.users.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable
    {columns}
    rows={users}
    rowKey={(u) => u.id}
    defaultSort={{ key: 'display_name', dir: 'asc' }}
    caption={t('admin.users.title')}
    searchable
  >
    {#snippet actions(u)}
      <button type="button" class="secondary" onclick={() => openEdit(u)}>{t('admin.edit')}</button>
      <a class="btn secondary" href={`/admin/users/${encodeURIComponent(u.id)}/effective`}>{t('admin.users.effective')}</a>
      {#if u.locked_until}
        <button type="button" class="secondary" onclick={call('POST', u, '/unlock')}>{t('admin.users.unlock')}</button>
      {/if}
      {#if u.totp_enrolled}
        <button type="button" class="secondary" onclick={() => confirm.ask(t('admin.users.confirm_totp_reset', { name: u.display_name }), call('POST', u, '/totp/reset'), t('admin.users.totp_reset'))}>
          {t('admin.users.totp_reset')}
        </button>
      {/if}
      {#if u.id !== $app.me?.id}
        <button type="button" class="danger" onclick={() => confirm.ask(t('admin.users.confirm_delete', { name: u.display_name }), call('DELETE', u, ''), t('admin.delete'))}>
          {t('admin.delete')}
        </button>
      {/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.users.edit') : t('admin.users.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('common.username')}</span><input bind:value={form.username} required autocomplete="off" /></label>
      <label class="field"><span>{t('common.display_name')}</span><input bind:value={form.display_name} autocomplete="off" /></label>
      {#if form.id === ''}
        <fieldset class="choices">
          <legend>{t('admin.users.kind')}</legend>
          <label><input type="radio" bind:group={form.kind} value="person" /> {t('admin.users.kinds.person')}</label>
          <label><input type="radio" bind:group={form.kind} value="service" /> {t('admin.users.kinds.service')}</label>
        </fieldset>
      {/if}
      {#if form.kind === 'person'}
        <label class="field">
          <span>{form.id ? t('admin.users.new_password') : t('common.password')}</span>
          <input type="password" bind:value={form.password} autocomplete="new-password" required={form.id === ''} />
        </label>
        <label class="field inline"><input type="checkbox" bind:checked={form.is_admin} /> {t('admin.users.admin')}</label>
      {/if}
      {#if form.id}
        <label class="field inline"><input type="checkbox" bind:checked={form.disabled} /> {t('admin.users.disabled')}</label>
      {/if}
      <label class="field">
        <span>{t('common.language')}</span>
        <select bind:value={form.locale}><option value="de">Deutsch</option><option value="en">English</option></select>
      </label>
      <RoleChoices {roles} bind:selected={form.role_ids} />
      {#if formAct.error}<p class="error" role="alert">{formAct.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={formAct.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
