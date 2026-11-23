<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { request } from '$lib/api';
  import { label } from '$lib/admin/format';
  import { listAreasWithFloors, listDevices, listRoles, listUsers, type AdminArea, type AdminDevice, type AdminUser, type EffectiveEntry, type Role } from '$lib/admin/types';
  import type { Floor } from '$lib/floors';
  import SubjectGrants from '$lib/components/admin/SubjectGrants.svelte';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import DataTable from '$lib/components/admin/DataTable.svelte';

  const id = $derived(page.params.id ?? '');
  let user = $state<AdminUser | null>(null);
  let isAdmin = $state(false);
  let entries = $state<EffectiveEntry[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let loaded = $state(false);
  let error = $state('');

  async function loadEffective() {
    const eff = await request<{ is_admin: boolean; capabilities: EffectiveEntry[] }>('GET', `/admin/users/${encodeURIComponent(id)}/effective`);
    entries = eff.capabilities;
    isAdmin = eff.is_admin;
  }
  async function reloadEffective() {
    try {
      await loadEffective();
    } catch (e) {
      error = errorMessage(e);
    }
  }
  onMount(async () => {
    try {
      const [, d, a, u, r] = await Promise.all([loadEffective(), listDevices(), listAreasWithFloors(), listUsers(), listRoles()]);
      devices = d;
      ({ areas, floors } = a);
      users = u;
      roles = r;
      user = u.find((x) => x.id === id) ?? null;
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
  });

  const device = (did: string) => devices.find((d) => d.id === did);
  const capName = (cid: string) => devices.flatMap((d) => d.capabilities).find((c) => c.id === cid)?.name ?? cid;
  const areaName = (aid: string | null | undefined) => areas.find((a) => a.id === aid)?.name ?? '';

  function targetName(kind: string, tid: string): string {
    if (kind === 'all') return t('admin.grants.targets.all');
    if (kind === 'area') return areaName(tid) || tid;
    if (kind === 'device') return device(tid)?.name ?? tid;
    return capName(tid);
  }
  function viaText(e: EffectiveEntry): string {
    if (!e.via) return isAdmin ? t('admin.effective.admin') : '';
    const subject =
      e.via.subject_kind === 'user'
        ? (users.find((u) => u.id === e.via!.subject_id)?.display_name ?? '')
        : t('admin.effective.role', { name: roles.find((r) => r.id === e.via!.subject_id)?.name ?? '' });
    return `${subject} → ${label('admin.grants.targets', e.via.target_kind)}: ${targetName(e.via.target_kind, e.via.target_id)}`;
  }

  const columns = [
    { key: 'area', label: t('admin.devices.area'), sortable: true, value: (e: EffectiveEntry) => areaName(device(e.device_id)?.area_id) },
    { key: 'device', label: t('admin.devices.device'), sortable: true, value: (e: EffectiveEntry) => device(e.device_id)?.name ?? e.device_id },
    { key: 'cap', label: t('admin.devices.capability'), sortable: true, value: (e: EffectiveEntry) => capName(e.capability_id) },
    { key: 'level', label: t('admin.grants.level'), sortable: true, value: (e: EffectiveEntry) => label('admin.grants.levels', e.level) },
    { key: 'via', label: t('admin.effective.via'), value: viaText }
  ];
</script>

<svelte:head><title>{t('admin.effective.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.effective.title')}{user ? `: ${user.display_name}` : ''}</h1>
{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if isAdmin}<p class="meta">{t('admin.effective.admin_note')}</p>{/if}
{#if loaded && user}
  <SubjectGrants subject={{ kind: 'user', id }} name={user.display_name} {users} {roles} {areas} {floors} {devices} onchanged={reloadEffective} />
  <h2 class="title">{t('admin.effective.all')}</h2>
{/if}
{#if loaded}
  <DataTable {columns} rows={entries} rowKey={(e) => e.capability_id} defaultSort={{ key: 'device', dir: 'asc' }} caption={t('admin.effective.title')} searchable />
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .title {
    font-size: var(--font-size-l);
    margin: var(--space-5) 0 var(--space-3);
  }
</style>
