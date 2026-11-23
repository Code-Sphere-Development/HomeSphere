<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { displayTypesFor, listAreas, listDevices, type AdminArea, type AdminDevice, type Group } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';

  let groups = $state<Group[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; name: string; area_id: string; display_type: string; member_ids: string[] }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [g, a] = await Promise.all([request<{ groups: Group[] }>('GET', '/admin/groups'), listAreas()]);
      groups = g.groups;
      areas = a;
      devices = await listDevices();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const members = $derived(devices.filter((d) => !d.is_group).sort((a, b) => a.name.localeCompare(b.name)));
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
    form = { id: '', name: '', area_id: '', display_type: '', member_ids: [] };
  };
  const openEdit = (g: Group) => {
    act.error = '';
    form = { id: g.id, name: g.name, area_id: g.area_id ?? '', display_type: g.display_override, member_ids: [...g.member_ids] };
  };
  function toggleMember(id: string, on: boolean) {
    if (!form) return;
    form.member_ids = on ? [...form.member_ids, id] : form.member_ids.filter((m) => m !== id);
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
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
          {#each areas as a (a.id)}<option value={a.id}>{a.name}</option>{/each}
        </select>
      </label>
      <label class="field">
        <span>{t('admin.devices.display_as')}</span>
        <select bind:value={form.display_type}>
          <option value="">{t('admin.groups.display_auto')}</option>
          {#each groupTypes as d (d)}<option value={d}>{label('display_types', d)}</option>{/each}
        </select>
      </label>
      <fieldset class="choices members">
        <legend>{t('admin.groups.members')}</legend>
        {#each members as d (d.id)}
          <label><input type="checkbox" checked={form.member_ids.includes(d.id)} onchange={(e) => toggleMember(d.id, e.currentTarget.checked)} /> {d.name}</label>
        {/each}
      </fieldset>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .members {
    max-height: 12rem;
    overflow-y: auto;
    flex-direction: column;
  }
</style>
