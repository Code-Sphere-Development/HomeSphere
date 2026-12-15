<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listDevices, listRoles, listUsers, type AdminDevice, type AdminUser, type Role } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { credentialsErrorMessage, errorMessage } from '$lib/errors';
  import { app } from '$lib/stores/app';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import ActionMenu, { type MenuItem } from '$lib/components/admin/ActionMenu.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import EmailAddresses from '$lib/components/settings/EmailAddresses.svelte';
  import RoleChoices from '$lib/components/admin/RoleChoices.svelte';
  import UserPresenceFields, { presenceForm, type PresenceForm, type UserPresence } from '$lib/components/admin/UserPresenceFields.svelte';

  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let devices = $state<AdminDevice[]>([]);
  // The presence of the users (GET /admin/persons): by user ID; persons
  // without a user are "not assigned" and managed on the helpers page.
  interface PersonState {
    id: string;
    user_id: string;
    present: boolean;
    uncertain: boolean;
    sources: string[];
  }
  let persons = $state<PersonState[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act(); // the actions of the list
  const formAct = new Act(credentialsErrorMessage); // the form has username and password
  const confirm = new Confirmer();

  async function load() {
    try {
      [users, roles] = await Promise.all([listUsers(), listRoles()]);
      loadError = '';
      // Presence is an extra: the list works without it.
      const [p, d] = await Promise.allSettled([request<{ persons: PersonState[] }>('GET', '/admin/persons'), listDevices()]);
      persons = p.status === 'fulfilled' ? p.value.persons : [];
      if (d.status === 'fulfilled') devices = d.value;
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

  const unassigned = $derived(persons.filter((p) => !p.user_id).length);
  /** "Zu Hause" / "Abwesend" (+ "unsicher") of the user's presence, "–" without sources. */
  function presenceText(u: AdminUser): string {
    const p = persons.find((x) => x.user_id === u.id);
    if (!p || p.sources.length === 0) return '–';
    return (p.present ? t('admin.users.presence.home') : t('admin.users.presence.away')) + (p.uncertain ? ` (${t('admin.users.presence.uncertain')})` : '');
  }

  const columns = [
    { key: 'display_name', label: t('common.display_name'), sortable: true },
    { key: 'username', label: t('common.username'), sortable: true },
    { key: 'kind', label: t('admin.users.kind'), sortable: true, value: (u: AdminUser) => t(`admin.users.kinds.${u.kind}`) },
    { key: 'roles', label: t('admin.users.roles'), value: roleNames },
    { key: 'presence', label: t('admin.users.presence.title'), sortable: true, value: presenceText },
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
    email: string;
    emails: string[]; // additional addresses (edit only)
    emails_draft: string;
    kind: string;
    locale: string;
    password: string;
    is_admin: boolean;
    disabled: boolean;
    role_ids: string[];
    presence: PresenceForm | null; // null: none (create, service account, load failed)
  }>(null);

  const openCreate = () => {
    formAct.error = '';
    form = { id: '', username: '', display_name: '', email: '', emails: [], emails_draft: '', kind: 'person', locale: 'de', password: '', is_admin: false, disabled: false, role_ids: [], presence: null };
  };
  const openEdit = async (u: AdminUser) => {
    formAct.error = '';
    form = { id: u.id, username: u.username, display_name: u.display_name, email: u.email ?? '', emails: [...(u.emails ?? [])], emails_draft: '', kind: u.kind, locale: u.locale || 'de', password: '', is_admin: u.is_admin, disabled: u.disabled, role_ids: [...u.role_ids], presence: null };
    if (u.kind !== 'person') return;
    try {
      const p = presenceForm(await request<UserPresence>('GET', `/admin/users/${encodeURIComponent(u.id)}/presence`));
      if (form?.id === u.id) form.presence = p;
    } catch {
      // The section stays away; the user can still be edited.
    }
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
          email: f.email.trim(),
          kind: f.kind,
          locale: f.locale,
          ...(person ? { password: f.password, is_admin: f.is_admin } : {}),
          role_ids: f.role_ids
        });
      } else {
        await request('PATCH', `/admin/users/${encodeURIComponent(f.id)}`, {
          username: f.username,
          display_name: f.display_name,
          email: f.email.trim(),
          emails: (f.emails_draft.trim() ? [...f.emails, f.emails_draft.trim()] : f.emails).map((a) => a.trim()),
          locale: f.locale,
          ...(person ? { is_admin: f.is_admin } : {}),
          disabled: f.disabled,
          role_ids: f.role_ids,
          ...(person && f.password ? { password: f.password } : {})
        });
        if (person && f.presence) {
          await request('PUT', `/admin/users/${encodeURIComponent(f.id)}/presence`, {
            sources: f.presence.sources,
            debounce_seconds: Math.round(f.presence.minutes * 60)
          });
        }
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
  /** Edit is the row's main action; the rarer ones (and deleting, which still asks) sit in the "⋯" menu. */
  const userMenu = (u: AdminUser): MenuItem[] => [
    { label: t('admin.users.effective'), href: `/admin/users/${encodeURIComponent(u.id)}/effective` },
    ...(u.locked_until ? [{ label: t('admin.users.unlock'), onclick: call('POST', u, '/unlock') }] : []),
    ...(u.totp_enrolled
      ? [{ label: t('admin.users.totp_reset'), onclick: () => confirm.ask(t('admin.users.confirm_totp_reset', { name: u.display_name }), call('POST', u, '/totp/reset'), t('admin.users.totp_reset')) }]
      : []),
    ...(u.id !== $app.me?.id
      ? [{ label: t('admin.delete'), danger: true, onclick: () => confirm.ask(t('admin.users.confirm_delete', { name: u.display_name }), call('DELETE', u, ''), t('admin.delete')) }]
      : [])
  ];
</script>

<svelte:head><title>{t('admin.users.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.users.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.users.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
{#if unassigned > 0}
  <p class="meta" role="status">{t('admin.users.presence.unassigned_notice', { n: unassigned })} <a href="/admin/helpers">{t('admin.users.presence.unassigned_link')}</a></p>
{/if}

{#if loaded}
  <DataTable
    {columns}
    rows={users}
    rowKey={(u) => u.id}
    defaultSort={{ key: 'display_name', dir: 'asc' }}
    caption={t('admin.users.title')}
    searchable
    searchPlaceholder={t('admin.search.users')}
  >
    {#snippet actions(u)}
      <button type="button" class="secondary" onclick={() => openEdit(u)}>{t('admin.edit')}</button>
      <ActionMenu name={u.display_name} items={userMenu(u)} />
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
        <label class="field"><span>{t('common.email')}</span><input type="email" bind:value={form.email} maxlength="254" autocomplete="off" /></label>
      {:else}
        <EmailAddresses bind:primary={form.email} bind:extras={form.emails} bind:draft={form.emails_draft} />
      {/if}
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
      {#if form.presence}<UserPresenceFields bind:form={form.presence} {devices} />{/if}
      {#if formAct.error}<p class="error" role="alert">{formAct.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={formAct.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
