<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { capabilityTypes, groupKinds, groupMemberChoices, kindsKey, type GroupValues } from '$lib/admin/groupmembers';
  import { listAreasWithFloors, listDevices, type AdminArea, type AdminDevice, type Group } from '$lib/admin/types';
  import { integrationResolver } from '$lib/integrations';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { app } from '$lib/stores/app';
  import type { LocalizedText } from '$lib/plugins';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import GroupDialog from '$lib/components/admin/GroupDialog.svelte';
  import { areaRanker, type Floor } from '$lib/floors';

  let groups = $state<Group[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let plugins = $state<{ id: string; name: LocalizedText; logo_url?: string }[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | GroupValues>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [g, a] = await Promise.all([request<{ groups: Group[] }>('GET', '/admin/groups'), listAreasWithFloors()]);
      groups = g.groups;
      ({ areas, floors } = a);
      devices = await listDevices();
      plugins = await request<{ plugins: { id: string; name: LocalizedText; logo_url?: string }[] }>('GET', '/admin/plugins')
        .then((r) => r.plugins)
        .catch(() => []);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  // Members are capabilities (lights, switches, windows, doors, other groups), not devices.
  const editing = $derived(form?.id ? (groups.find((g) => g.id === form?.id) ?? null) : null);
  const integrationOf = $derived(integrationResolver($app.plugins, plugins, $locale));
  const choices = $derived(
    groupMemberChoices(devices, groups, editing, areaRanker(areas, floors), (id) => areas.find((a) => a.id === id)?.name ?? '', (id) => integrationOf(id).name) // by room (floor), then name
  );
  const typeOf = $derived(capabilityTypes(devices));
  const areaName = (g: Group) => areas.find((a) => a.id === g.area_id)?.name ?? '';
  const kindLabel = (g: Group) => t(`admin.groups.kinds.${kindsKey(groupKinds(g, typeOf))}`);

  const columns = $derived([
    { key: 'name', label: t('admin.groups.name'), sortable: true },
    { key: 'area', label: t('admin.devices.area'), sortable: true, value: (g: Group) => areaName(g) || t('devices.no_area') },
    { key: 'kind', label: t('admin.groups.kind'), sortable: true, value: kindLabel },
    { key: 'members', label: t('admin.groups.members'), sortable: true, value: (g: Group) => g.member_ids.length }
  ]);

  const openCreate = () => {
    act.error = '';
    form = { id: '', name: '', area_id: '', display_type: '', member_ids: [] };
  };
  const openEdit = (g: Group) => {
    act.error = '';
    form = { id: g.id, name: g.name, area_id: g.area_id ?? '', display_type: g.display_override, member_ids: [...g.member_ids] };
  };

  async function save(f: GroupValues) {
    if (f.member_ids.length === 0) return;
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/groups/${encodeURIComponent(f.id)}`, { name: f.name, area_id: f.area_id || null, display_type: f.display_type, member_ids: f.member_ids })
        : request('POST', '/admin/groups', { name: f.name, area_id: f.area_id, display_type: f.display_type, member_ids: f.member_ids })
    );
    if (ok) {
      form = null;
      await load();
    }
  }
  async function remove(g: Group) {
    if (await act.run(() => request('DELETE', `/admin/groups/${encodeURIComponent(g.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.groups.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.groups.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.groups.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={groups} rowKey={(g) => g.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.groups.title')} emptyTitle={t('admin.groups.empty_title')} empty={t('admin.groups.empty')}>
    {#snippet actions(g)}
      <button type="button" class="secondary" onclick={() => openEdit(g)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.groups.confirm_delete', { name: g.name }), () => remove(g), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  {#key form}
    <GroupDialog initial={form} {choices} {areas} {floors} busy={act.busy} error={act.error} onsave={save} oncancel={() => (form = null)} />
  {/key}
{/if}

<ConfirmHost c={confirm} />
