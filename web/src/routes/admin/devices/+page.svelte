<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreas, listDevices, listSuggestions, type AdminArea, type AdminDevice, type Suggestion } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';
  import LinkButton from '$lib/components/LinkButton.svelte';

  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let suggestions = $state<Suggestion[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let unassigned = $state(false);
  let withSuggestion = $state(false);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      [devices, areas, suggestions] = await Promise.all([listDevices(unassigned), listAreas(), listSuggestions()]);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const suggested = $derived(
    new Set(suggestions.filter((s) => s.status === 'open').flatMap((s) => [s.device_a, s.device_b]))
  );
  const rows = $derived(devices.filter((d) => !d.is_group && (!withSuggestion || suggested.has(d.id))));
  const areaName = (d: AdminDevice) => areas.find((a) => a.id === d.area_id)?.name ?? '';

  const columns = [
    {
      key: 'area',
      label: t('admin.devices.area'),
      sortable: true,
      value: (d: AdminDevice) => areaName(d) || t('devices.no_area'),
      // Room (unassigned last), then the device's name: the default order.
      sortValue: (d: AdminDevice) => [areaName(d) ? 0 : 1, areaName(d), d.name]
    },
    { key: 'name', label: t('admin.devices.device'), sortable: true },
    { key: 'category', label: t('admin.devices.category'), sortable: true },
    { key: 'caps', label: t('admin.devices.capabilities'), sortable: true, value: (d: AdminDevice) => d.capabilities.length },
    { key: 'hint', label: t('admin.devices.hint'), value: (d: AdminDevice) => (suggested.has(d.id) ? t('admin.devices.has_suggestion') : '') }
  ];

  async function remove(d: AdminDevice) {
    if (await act.run(() => request('DELETE', `/admin/devices/${encodeURIComponent(d.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.devices.title')}</title></svelte:head>

<AdminTabs />
<div class="page-head">
  <h1 class="page-title">{t('admin.devices.title')}</h1>
  <div class="actions">
    <LinkButton href="/devices">{t('admin.devices.all_action')}</LinkButton>
    <LinkButton href="/admin/merge">{t('admin.devices.merge_action')}</LinkButton>
  </div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

<div class="row filters">
  <label class="field inline"><input type="checkbox" bind:checked={unassigned} onchange={load} /> {t('admin.devices.filter_unassigned')}</label>
  <label class="field inline"><input type="checkbox" bind:checked={withSuggestion} /> {t('admin.devices.filter_suggestion')}</label>
</div>

{#if loaded}
  <DataTable {columns} {rows} rowKey={(d) => d.id} defaultSort={{ key: 'area', dir: 'asc' }} caption={t('admin.devices.title')} searchable>
    {#snippet cell(d, col, text)}
      {#if col.key === 'name'}<a href={`/admin/devices/${encodeURIComponent(d.id)}`}>{text}</a>{:else}{text}{/if}
    {/snippet}
    {#snippet actions(d)}
      <a href={`/admin/devices/${encodeURIComponent(d.id)}`}>{t('admin.edit')}</a>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.devices.confirm_delete', { name: d.name }), () => remove(d), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<ConfirmHost c={confirm} />
