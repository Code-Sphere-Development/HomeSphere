<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { groupMemberChoices, roomMembers } from '$lib/admin/groupmembers';
  import { displayTypesFor, listAreasWithFloors, listDevices, type AdminArea, type AdminDevice, type Group } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import { areaRanker, type Floor } from '$lib/floors';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';

  let groups = $state<Group[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; name: string; area_id: string; display_type: string; member_ids: string[] }>(null);
  let fromArea = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [g, a] = await Promise.all([request<{ groups: Group[] }>('GET', '/admin/groups'), listAreasWithFloors()]);
      groups = g.groups;
      ({ areas, floors } = a);
      devices = await listDevices();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  // Members are capabilities (lights, switches, other groups), not devices.
  const editing = $derived(form?.id ? (groups.find((g) => g.id === form?.id) ?? null) : null);
  const choices = $derived(
    groupMemberChoices(devices, groups, editing, areaRanker(areas, floors)) // by room (floor), then name
  );
  const groupTypes = displayTypesFor('switch');
  const areaName = (g: Group) => areas.find((a) => a.id === g.area_id)?.name ?? '';

  const columns = [
    { key: 'name', label: t('admin.groups.name'), sortable: true },
    { key: 'area', label: t('admin.devices.area'), sortable: true, value: (g: Group) => areaName(g) || t('devices.no_area') },
    { key: 'type', label: t('admin.devices.display_as'), sortable: true, value: (g: Group) => (g.display_override ? label('display_types', g.display_override) : '') },
    { key: 'members', label: t('admin.groups.members'), sortable: true, value: (g: Group) => g.member_ids.length }
  ];

  const openCreate = () => {
    act.error = '';
    fromArea = '';
    form = { id: '', name: '', area_id: '', display_type: '', member_ids: [] };
  };
  const openEdit = (g: Group) => {
    act.error = '';
    fromArea = '';
    form = { id: g.id, name: g.name, area_id: g.area_id ?? '', display_type: g.display_override, member_ids: [...g.member_ids] };
  };
  // Preselects the lights (or switches) of a room; added to the members already chosen.
  function takeFromArea(type: 'light' | 'switch') {
    if (!form || !fromArea) return;
    form.member_ids = [...new Set([...form.member_ids, ...roomMembers(devices, fromArea, type)])];
    if (!form.name) form.name = `${areas.find((a) => a.id === fromArea)?.name ?? ''} ${t(type === 'light' ? 'admin.groups.suffix_light' : 'admin.groups.suffix_switch')}`.trim();
    if (!form.area_id) form.area_id = fromArea;
  }
  function toggleMember(id: string, on: boolean) {
    if (!form) return;
    form.member_ids = on ? [...form.member_ids, id] : form.member_ids.filter((m) => m !== id);
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f || f.member_ids.length === 0) return;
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

<AdminTabs />
<div class="page-head">
  <h1 class="page-title">{t('admin.groups.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.groups.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={groups} rowKey={(g) => g.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.groups.title')}>
    {#snippet actions(g)}
      <button type="button" class="secondary" onclick={() => openEdit(g)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.groups.confirm_delete', { name: g.name }), () => remove(g), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.groups.edit') : t('admin.groups.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.groups.name')}</span><input bind:value={form.name} required /></label>
      <label class="field">
        <span>{t('admin.devices.area')}</span>
        <select bind:value={form.area_id}>
          <option value="">{t('devices.no_area')}</option>
          <AreaOptions {areas} {floors} />
        </select>
      </label>
      <label class="field">
        <span>{t('admin.devices.display_as')}</span>
        <select bind:value={form.display_type}>
          <option value="">{t('admin.groups.display_auto')}</option>
          {#each groupTypes as d (d)}<option value={d}>{label('display_types', d)}</option>{/each}
        </select>
      </label>
      <div class="field from-area">
        <label for="group-from-area">{t('admin.groups.from_area')}</label>
        <div class="row">
          <select id="group-from-area" bind:value={fromArea}>
            <option value="">{t('admin.groups.from_area_choose')}</option>
            <AreaOptions {areas} {floors} />
          </select>
          <button type="button" class="secondary" disabled={!fromArea} onclick={() => takeFromArea('light')}>{t('admin.groups.take_lights')}</button>
          <button type="button" class="secondary" disabled={!fromArea} onclick={() => takeFromArea('switch')}>{t('admin.groups.take_switches')}</button>
        </div>
      </div>
      <fieldset class="choices members">
        <legend>{t('admin.groups.members')}</legend>
        {#each choices as d (d.id)}
          {#if d.options.length === 1}
            {@const c = d.options[0]}
            <label><input type="checkbox" checked={form.member_ids.includes(c.id)} onchange={(e) => toggleMember(c.id, e.currentTarget.checked)} /> {d.name}</label>
          {:else}
            <span class="device">{d.name}</span>
            {#each d.options as c (c.id)}
              <label class="cap"><input type="checkbox" checked={form.member_ids.includes(c.id)} onchange={(e) => toggleMember(c.id, e.currentTarget.checked)} /> {c.name}</label>
            {/each}
          {/if}
        {:else}
          <span class="meta">{t('admin.groups.no_choices')}</span>
        {/each}
      </fieldset>
      {#if form.member_ids.length === 0}<p class="meta" id="group-members-hint">{t('admin.groups.members_required')}</p>{/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy || form.member_ids.length === 0} aria-describedby={form.member_ids.length === 0 ? 'group-members-hint' : undefined}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .from-area .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .members {
    max-height: 16rem;
    overflow-y: auto;
    flex-direction: column;
  }
  .device {
    font-size: var(--font-size-s);
    font-weight: 600;
    margin-block-start: var(--space-1);
  }
  .cap {
    padding-inline-start: var(--space-4);
  }
</style>
