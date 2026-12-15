<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { label } from '$lib/admin/format';
  import type { FilterChip } from '$lib/admin/table';
  import { listAreasWithFloors, listDevices, type AdminArea, type AdminCapability, type AdminDevice } from '$lib/admin/types';
  import { areaRanker, areaWithFloor, type Floor } from '$lib/floors';
  import { currentState, loadDevices, type Capability } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import { formatNumber, locale, t } from '$lib/i18n';
  import type { LocalizedText } from '$lib/plugins';
  import { integrationResolver } from '$lib/integrations';
  import { app } from '$lib/stores/app';
  import { describe } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import FilterBar from '$lib/components/admin/FilterBar.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';
  import { displayName } from '$lib/text';

  /**
   * Verwaltung › Geräte & Dienste › Entitäten: every capability of every
   * device as one row (like Home Assistant's entities), with its current
   * value. Disabled ones only with the filter. A row opens its device.
   */
  type Row = { cap: AdminCapability; device: AdminDevice; part: 'controls' | 'sensors' };

  let devices = $state<AdminDevice[]>([]);
  let live = $state(new Map<string, Capability>());
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let plugins = $state<{ id: string; name: LocalizedText }[]>([]);
  let loaded = $state(false);
  let loadError = $state('');

  let query = $state('');
  let part = $state(''); // '' all, 'controls', 'sensors'
  let displayType = $state('');
  let showDisabled = $state(false);

  async function load() {
    try {
      let rooms, viewer;
      [devices, rooms, viewer, plugins] = await Promise.all([
        listDevices(),
        listAreasWithFloors(),
        loadDevices(),
        request<{ plugins: { id: string; name: LocalizedText }[] }>('GET', '/admin/plugins')
          .then((r) => r.plugins)
          .catch(() => [])
      ]);
      ({ areas, floors } = rooms);
      live = new Map(viewer.flatMap((d) => d.capabilities.map((c) => [c.id, c] as const)));
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const readOnlyTypes = new Set(['sensor', 'binary_sensor', 'event', 'generic']);
  const partOf = (c: AdminCapability): Row['part'] => {
    const v = live.get(c.id);
    return (v ? (v.commands ?? []).length > 0 : !readOnlyTypes.has(c.type)) ? 'controls' : 'sensors';
  };
  const rows = $derived(
    devices
      .filter((d) => !d.is_group)
      .flatMap((d) => d.capabilities.map((cap): Row => ({ cap, device: d, part: partOf(cap) })))
  );
  const pluginName = (id: string) => integrationResolver($app.plugins, plugins, $locale)(id).name;
  const roomOf = (d: AdminDevice) => areaWithFloor(areas.find((a) => a.id === d.area_id), floors);
  const rankArea = $derived(areaRanker(areas, floors));
  const typeLabel = (dt: string) => label('display_types', dt);
  const valueOf = (r: Row) => {
    if (r.cap.disabled) return t('admin.devices.disabled_section');
    const v = live.get(r.cap.id);
    return v ? describe(v, currentState(v, $states.get(v.id)), t).text : '';
  };
  const usedTypes = $derived([...new Set(rows.map((r) => r.cap.display_type))].sort((a, b) => typeLabel(a).localeCompare(typeLabel(b))));

  const shown = $derived(
    rows.filter((r) => {
      if (r.cap.disabled && !showDisabled) return false;
      if (part && r.part !== part) return false;
      if (displayType && r.cap.display_type !== displayType) return false;
      const q = query.trim().toLocaleLowerCase($locale);
      return !q || [r.cap.name, displayName(r.device.name), roomOf(r.device)].some((s) => s.toLocaleLowerCase($locale).includes(q));
    })
  );

  // Counts over all entities (disabled included), independent of the filters;
  // "shown" only appears while a filter or search narrows the list.
  const disabledCount = $derived(rows.filter((r) => r.cap.disabled).length);
  const filtered = $derived(shown.length !== rows.length - (showDisabled ? 0 : disabledCount));

  const chips = $derived.by(() => {
    const out: FilterChip[] = [];
    if (part) out.push({ key: 'part', label: t(`admin.devices.${part}`), remove: () => (part = '') });
    if (displayType) out.push({ key: 'type', label: `${t('admin.devices.type')}: ${typeLabel(displayType)}`, remove: () => (displayType = '') });
    if (showDisabled) out.push({ key: 'disabled', label: t('admin.entities.show_disabled'), remove: () => (showDisabled = false) });
    return out;
  });
  const resetFilters = () => ((part = ''), (displayType = ''), (showDisabled = false));

  const columns = [
    { key: 'name', label: t('admin.entities.name'), sortable: true, value: (r: Row) => r.cap.name, sortValue: (r: Row) => [r.cap.name.toLocaleLowerCase(), displayName(r.device.name).toLocaleLowerCase()] },
    { key: 'device', label: t('admin.entities.device'), sortable: true, value: (r: Row) => displayName(r.device.name) },
    {
      key: 'area',
      label: t('admin.devices.area'),
      sortable: true,
      value: (r: Row) => roomOf(r.device),
      sortValue: (r: Row) => [Math.min(rankArea(r.device.area_id), Number.MAX_SAFE_INTEGER), displayName(r.device.name).toLocaleLowerCase()]
    },
    { key: 'part', label: t('admin.entities.part'), sortable: true, value: (r: Row) => t(`admin.devices.${r.part}`) },
    { key: 'type', label: t('admin.devices.type'), sortable: true, value: (r: Row) => typeLabel(r.cap.display_type) },
    { key: 'value', label: t('admin.entities.value'), value: valueOf },
    { key: 'source', label: t('admin.devices.integration'), sortable: true, value: (r: Row) => [...new Set(r.device.sources.map((s) => pluginName(s.plugin_id)))].join(', ') }
  ];
</script>

<svelte:head><title>{t('admin.entities.title')}</title></svelte:head>

<AdminTabs />
<div class="page-head">
  <h1 class="page-title">{t('admin.entities.title')}</h1>
</div>
<p class="meta">{t('admin.entities.intro')}</p>
{#if loaded && !loadError}
  <p class="counts" aria-live="polite">
    <strong>{t('admin.entities.count_total', { count: formatNumber(rows.length) })}</strong>
    {#if disabledCount}<span>{t('admin.entities.count_disabled', { count: formatNumber(disabledCount) })}</span>{/if}
    {#if filtered}<span>{t('admin.entities.count_shown', { count: formatNumber(shown.length) })}</span>{/if}
  </p>
{/if}
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

<FilterBar bind:query placeholder={t('admin.search.entities')} {chips} onreset={resetFilters} id="entity-filters">
  <label class="field">
    <span>{t('admin.entities.part')}</span>
    <select bind:value={part}>
      <option value="">{t('admin.devices.all')}</option>
      <option value="controls">{t('admin.devices.controls')}</option>
      <option value="sensors">{t('admin.devices.sensors')}</option>
    </select>
  </label>
  <label class="field">
    <span>{t('admin.devices.type')}</span>
    <select bind:value={displayType}>
      <option value="">{t('admin.devices.all')}</option>
      {#each usedTypes as dt (dt)}<option value={dt}>{typeLabel(dt)}</option>{/each}
    </select>
  </label>
  <label class="field inline"><input type="checkbox" bind:checked={showDisabled} /> {t('admin.entities.show_disabled')}</label>
</FilterBar>

{#if loaded}
  <DataTable
    {columns}
    rows={shown}
    filtered={chips.length > 0}
    onreset={resetFilters}
    rowKey={(r) => r.cap.id}
    defaultSort={{ key: 'area', dir: 'asc' }}
    caption={t('admin.entities.title')}
    rowHref={(r) => `/admin/devices/${encodeURIComponent(r.device.id)}`}
    empty={t('admin.entities.none')}
  >
    {#snippet cell(r, col, text)}
      {#if col.key === 'name'}
        <a href={`/admin/devices/${encodeURIComponent(r.device.id)}`} class:muted={r.cap.disabled}>{text}</a>
      {:else}{text}{/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .counts {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-3);
    margin: 0 0 var(--space-3);
    color: var(--color-text-muted);
  }
  .counts strong {
    color: var(--color-text);
  }
  .muted {
    color: var(--color-text-muted);
  }
</style>
