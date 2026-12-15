<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { grantTargetName, grantValidity } from '$lib/admin/grants';
  import { listAreasWithFloors, listDevices, listRoles, listUsers, type AdminArea, type AdminDevice, type AdminUser, type Grant, type Role } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import type { FilterChip } from '$lib/admin/table';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import FilterBar from '$lib/components/admin/FilterBar.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import GrantDialog from '$lib/components/admin/GrantDialog.svelte';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import { areaWithFloor, type Floor } from '$lib/floors';

  let grants = $state<Grant[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let fUser = $state('');
  let fRole = $state('');
  let fTarget = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  async function loadGrants() {
    const q = new URLSearchParams();
    if (fUser) q.set('user_id', fUser);
    if (fRole) q.set('role_id', fRole);
    if (fTarget) q.set('target_id', fTarget);
    const s = q.toString();
    try {
      grants = (await request<{ grants: Grant[] }>('GET', `/admin/grants${s ? `?${s}` : ''}`)).grants;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  onMount(async () => {
    try {
      let rooms;
      [users, roles, rooms, devices] = await Promise.all([listUsers(), listRoles(), listAreasWithFloors(), listDevices()]);
      ({ areas, floors } = rooms);
    } catch (e) {
      loadError = errorMessage(e);
    }
    await loadGrants();
    loaded = true;
  });

  const nonGroups = $derived(devices.filter((d) => !d.is_group));

  const targetName = (g: Grant) => grantTargetName(g, { areas, floors, devices });
  const validity = grantValidity;
  const subject = (g: Grant) => (g.role_id ? t('admin.effective.role', { name: g.subject_name }) : g.subject_name);

  // The search filters what is loaded; user, role and target ask the core.
  let query = $state('');
  const shownGrants = $derived.by(() => {
    const q = query.trim().toLocaleLowerCase();
    return q ? grants.filter((g) => [subject(g), targetName(g)].some((x) => x.toLocaleLowerCase().includes(q))) : grants;
  });
  const targetLabel = (id: string) => {
    const a = areas.find((x) => x.id === id);
    return a ? `${t('admin.grants.targets.area')}: ${areaWithFloor(a, floors)}` : `${t('admin.grants.targets.device')}: ${devices.find((d) => d.id === id)?.name ?? id}`;
  };
  const chips = $derived.by((): FilterChip[] => {
    const out: FilterChip[] = [];
    const drop = (fn: () => void) => () => (fn(), void loadGrants());
    if (fUser) out.push({ key: 'user', label: `${t('admin.grants.filter_user')}: ${users.find((u) => u.id === fUser)?.display_name ?? fUser}`, remove: drop(() => (fUser = '')) });
    if (fRole) out.push({ key: 'role', label: `${t('admin.grants.filter_role')}: ${roles.find((r) => r.id === fRole)?.name ?? fRole}`, remove: drop(() => (fRole = '')) });
    if (fTarget) out.push({ key: 'target', label: `${t('admin.grants.filter_target')}: ${targetLabel(fTarget)}`, remove: drop(() => (fTarget = '')) });
    return out;
  });
  function resetFilters() {
    fUser = fRole = fTarget = '';
    void loadGrants();
  }

  const columns = [
    {
      key: 'subject',
      label: t('admin.grants.subject'),
      sortable: true,
      value: subject,
      // Subject, then kind of target, then its name (the default order).
      sortValue: (g: Grant) => [g.subject_name, g.role_id ? 1 : 0, g.target_kind, targetName(g)]
    },
    { key: 'kind', label: t('admin.grants.target_kind'), sortable: true, value: (g: Grant) => label('admin.grants.targets', g.target_kind) },
    { key: 'target', label: t('admin.grants.target'), sortable: true, value: targetName },
    { key: 'level', label: t('admin.grants.level'), sortable: true, value: (g: Grant) => label('admin.grants.levels', g.level) },
    { key: 'valid', label: t('admin.grants.validity'), value: validity }
  ];

  // The dialog (shared with the role and user pages): undefined = closed, null = new grant.
  let editing = $state<Grant | null | undefined>(undefined);
  const openCreate = () => (editing = null);
  const openEdit = (g: Grant) => (editing = g);

  async function remove(g: Grant) {
    if (await act.run(() => request('DELETE', `/admin/grants/${encodeURIComponent(g.id)}`))) await loadGrants();
  }
</script>

<svelte:head><title>{t('admin.grants.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.grants.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.grants.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

<FilterBar {chips} onreset={resetFilters} id="grant-filters">
  {#snippet search()}
    <label class="field"><span>{t('common.search')}</span><input type="search" bind:value={query} /></label>
  {/snippet}
  <label class="field">
    <span>{t('admin.grants.filter_user')}</span>
    <select bind:value={fUser} onchange={loadGrants}>
      <option value="">{t('admin.all')}</option>
      {#each users as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('admin.grants.filter_role')}</span>
    <select bind:value={fRole} onchange={loadGrants}>
      <option value="">{t('admin.all')}</option>
      {#each roles as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('admin.grants.filter_target')}</span>
    <select bind:value={fTarget} onchange={loadGrants}>
      <option value="">{t('admin.all')}</option>
      <AreaOptions {areas} {floors} label={t('admin.grants.targets.area') + ': '} />
      {#each nonGroups as d (d.id)}<option value={d.id}>{t('admin.grants.targets.device')}: {d.name}</option>{/each}
    </select>
  </label>
</FilterBar>

{#if loaded}
  <DataTable {columns} rows={shownGrants} filtered={chips.length > 0} onreset={resetFilters} rowKey={(g) => g.id} defaultSort={{ key: 'subject', dir: 'asc' }} caption={t('admin.grants.title')}>
    {#snippet actions(g)}
      <button type="button" class="secondary" onclick={() => openEdit(g)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.grants.confirm_delete', { subject: subject(g), target: targetName(g) }), () => remove(g), t('admin.delete'))}>
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if editing !== undefined}
  <GrantDialog
    grant={editing}
    {users}
    {roles}
    {areas}
    {floors}
    {devices}
    oncancel={() => (editing = undefined)}
    onsaved={async () => {
      editing = undefined;
      await loadGrants();
    }}
  />
{/if}

<ConfirmHost c={confirm} />
