<script lang="ts">
  import { page } from '$app/state';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { listAreasWithFloors, listDevices, listRoles, listUsers, type AdminArea, type AdminDevice, type AdminUser, type Role } from '$lib/admin/types';
  import { compareNames, type Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import SubjectGrants from '$lib/components/admin/SubjectGrants.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /** Verwaltung › Benutzer › Rollen › a role: name, 2FA, its rights and members. */
  const id = $derived(page.params.id ?? '');
  let role = $state<Role | null>(null);
  let roles = $state<Role[]>([]);
  let users = $state<AdminUser[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let form = $state({ name: '', require_2fa: false });
  let saved = $state(false);
  // The role's settings are edited in a dialog; the page shows them read-only.
  let editOpen = $state(false);
  const act = new Act();

  async function load(roleId: string) {
    loaded = false;
    try {
      let rooms;
      [roles, users, rooms, devices] = await Promise.all([listRoles(), listUsers(), listAreasWithFloors(), listDevices()]);
      ({ areas, floors } = rooms);
      role = roles.find((r) => r.id === roleId) ?? null;
      if (role) form = { name: role.name, require_2fa: role.require_2fa };
      error = role ? '' : t('errors.not_found');
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
  }
  $effect(() => {
    void load(id);
  });

  const members = $derived(users.filter((u) => u.role_ids.includes(id)).sort((a, b) => compareNames(a.display_name, b.display_name)));

  async function save(e: Event) {
    e.preventDefault();
    saved = false;
    if (await act.run(() => request('PATCH', `/admin/roles/${encodeURIComponent(id)}`, { name: form.name, require_2fa: form.require_2fa }))) {
      saved = true;
      role = { id, ...form };
      editOpen = false;
    }
  }

  function openEdit() {
    if (role) form = { name: role.name, require_2fa: role.require_2fa };
    act.error = '';
    saved = false;
    editOpen = true;
  }
</script>

<svelte:head><title>{role?.name ?? t('admin.roles.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{role?.name ?? t('admin.roles.title')}</h1>
  {#if role}<div class="actions"><button type="button" onclick={openEdit}>{t('admin.edit')}</button></div>{/if}
</div>
{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if role}
  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  <dl class="card summary">
    <dt>{t('admin.roles.name')}</dt><dd>{role.name}</dd>
    <dt>{t('admin.roles.require_2fa')}</dt><dd>{role.require_2fa ? t('admin.yes') : t('admin.no')}</dd>
  </dl>
  {#if editOpen}
    <Dialog title={t('admin.edit')} oncancel={() => (editOpen = false)}>
      <form class="settings" onsubmit={save}>
        <label class="field"><span>{t('admin.roles.name')}</span><input bind:value={form.name} required /></label>
        <label class="field inline"><input type="checkbox" bind:checked={form.require_2fa} /> {t('admin.roles.require_2fa')}</label>
        {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
        <div class="actions">
          <button type="button" class="secondary" onclick={() => (editOpen = false)}>{t('common.cancel')}</button>
          <button type="submit" disabled={act.busy}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  {/if}

  {#key id}
    <SubjectGrants subject={{ kind: 'role', id }} name={t('admin.effective.role', { name: role.name })} {users} {roles} {areas} {floors} {devices} />
  {/key}

  <h2 class="title">{t('admin.roles.members')}</h2>
  {#if members.length === 0}
    <p class="meta">{t('admin.roles.no_members')}</p>
  {:else}
    <ul class="members">
      {#each members as u (u.id)}
        <li><a href={`/admin/users/${encodeURIComponent(u.id)}/effective`}>{u.display_name}</a> <span class="meta">{u.username}</span></li>
      {/each}
    </ul>
  {/if}
{/if}

<style>
  .settings {
    display: grid;
    gap: var(--space-3);
  }
  .summary {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-2) var(--space-4);
    margin: 0;
  }
  .summary dt {
    color: var(--color-text-muted);
  }
  .summary dd {
    margin: 0;
  }
  .title {
    font-size: var(--font-size-l);
    margin: var(--space-5) 0 var(--space-3);
  }
  .members {
    margin: 0;
    padding-inline-start: var(--space-5);
    display: grid;
    gap: var(--space-1);
  }
</style>
