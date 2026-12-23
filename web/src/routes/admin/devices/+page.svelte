<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { mdiCogOutline } from '@mdi/js';
  import { isDetailPage } from '$lib/admin-nav';
  import { app } from '$lib/stores/app';
  import { mdiAlertCircleOutline, mdiCheckCircleOutline, mdiCircleHalfFull, mdiHelpCircleOutline } from '@mdi/js';
  import { request } from '$lib/api';
  import { label } from '$lib/admin/format';
  import type { FilterChip } from '$lib/admin/table';
  import { autoDeviceType, isMobile, listAreasWithFloors, listDevices, listSuggestions, type AdminArea, type AdminDevice, type Suggestion } from '$lib/admin/types';
  import { areaRanker, areaWithFloor, type Floor } from '$lib/floors';
  import { iconPath } from '$lib/icons';
  import { localized, type LocalizedText } from '$lib/plugins';
  import { integrationResolver } from '$lib/integrations';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import FilterBar from '$lib/components/admin/FilterBar.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import Badge from '$lib/components/market/Badge.svelte';
  import LinkButton from '$lib/components/LinkButton.svelte';
  import { builtinIntegration } from '$lib/builtin-integrations';
  import PluginLogo from '$lib/components/PluginLogo.svelte';
  import { tileColor } from '$lib/tile-color';
  import { displayName } from '$lib/text';

  /**
   * Verwaltung › Geräte & Dienste › Geräte: managing, not controlling. A
   * table of the devices and their properties (no live controls, no state
   * previews); a row opens the device's page.
   */
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let plugins = $state<{ id: string; name: LocalizedText; logo_url?: string }[]>([]);
  let suggestions = $state<Suggestion[]>([]);
  let loaded = $state(false);
  let loadError = $state('');

  // Search stays visible; the other filters open behind "Filter".
  let query = $state('');
  let area = $state(''); // '' all, '-' without room, else an area ID
  // ?plugin=<id> (from Integrationen): the devices of that integration.
  let plugin = $state(page.url.searchParams.get('plugin') ?? '');
  // The integration shown with its settings and pages: the one filtered by.
  const integration = $derived(plugin ? ($app.plugins.find((p) => p.plugin_id === plugin) ?? null) : null);
  const integrationPages = $derived(integration ? integration.pages.filter((pg) => !isDetailPage(integration, pg.id)) : []);
  let displayType = $state('');
  let problemsOnly = $state(false);
  let withSuggestion = $state(false);
  let status = $state(''); // '' all, 'active', 'disabled'

  async function load() {
    try {
      let rooms;
      [devices, rooms, suggestions, plugins] = await Promise.all([
        listDevices(),
        listAreasWithFloors(),
        listSuggestions(),
        request<{ plugins: { id: string; name: LocalizedText; logo_url?: string }[] }>('GET', '/admin/plugins')
          .then((r) => r.plugins)
          .catch(() => [])
      ]);
      ({ areas, floors } = rooms);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const suggested = $derived(new Set(suggestions.filter((s) => s.status === 'open').flatMap((s) => [s.device_a, s.device_b])));
  // The integration shown by its name (from the manifest), the ID only as the last resort; sort, filter and search use the name.
  const integrationOf = $derived(integrationResolver($app.plugins, plugins, $locale));
  const pluginName = (id: string) => integrationOf(id).name;
  const pluginsOf = (d: AdminDevice) => [...new Set(d.sources.map((s) => s.plugin_id))];
  const typesOf = (d: AdminDevice) => [...new Set(d.capabilities.map((c) => c.display_type))];
  const typeLabel = (dt: string) => label('display_types', dt);
  const roomOf = (d: AdminDevice) => areaWithFloor(areas.find((a) => a.id === d.area_id), floors);
  // Rooms in the core's order (floor level, then name); devices without one last.
  const rankArea = $derived(areaRanker(areas, floors));
  // A disabled device raises no problem (it is not monitored).
  const problem = (d: AdminDevice) => !d.disabled && d.availability !== 'available';

  const AVAIL_ICON: Record<string, string> = {
    available: mdiCheckCircleOutline,
    unavailable: mdiAlertCircleOutline,
    partial: mdiCircleHalfFull,
    unknown: mdiHelpCircleOutline
  };
  // Why a state reads as it does, where it is not obvious: "unknown" is nothing reported yet.
  const availHint = (d: AdminDevice) => (d.availability === 'unknown' ? t('admin.devices.availability_hint.unknown') : undefined);
  /** The most type chips a card shows; the rest is "+n". */
  const MAX_CHIPS = 3;
  /** The line under the name of a card: integration · room (the room only where there is one to show). */
  const subline = (d: AdminDevice) => [pluginsOf(d).map(pluginName).join(', '), roomOf(d) || (isMobile(d) ? '' : t('devices.no_area'))].filter(Boolean).join(' · ');
  const availText = (d: AdminDevice) => t(`admin.devices.availability.${d.availability}`);

  // What the filters can offer: only values that occur, by their label.
  const usedPlugins = $derived([...new Set(devices.flatMap(pluginsOf))].sort((a, b) => pluginName(a).localeCompare(pluginName(b), $locale)));
  const usedTypes = $derived([...new Set(devices.flatMap(typesOf))].sort((a, b) => typeLabel(a).localeCompare(typeLabel(b), $locale)));

  const rows = $derived.by(() => {
    const q = query.trim().toLocaleLowerCase();
    return devices.filter(
      (d) =>
        !d.is_group &&
        (!q || [displayName(d.name), d.name, d.manufacturer, d.model, roomOf(d), ...pluginsOf(d).map(pluginName)].some((s) => s.toLocaleLowerCase().includes(q))) &&
        (area === '' || (area === '-' ? !d.area_id && !isMobile(d) : d.area_id === area)) &&
        (plugin === '' || pluginsOf(d).includes(plugin)) &&
        (displayType === '' || typesOf(d).includes(displayType)) &&
        (status === '' || (status === 'disabled') === !!d.disabled) &&
        (!problemsOnly || problem(d)) &&
        (!withSuggestion || suggested.has(d.id))
    );
  });

  const chips = $derived.by((): FilterChip[] => {
    const out: FilterChip[] = [];
    if (area) out.push({ key: 'area', label: `${t('admin.devices.area')}: ${area === '-' ? t('devices.no_area') : roomOf({ area_id: area } as AdminDevice)}`, remove: () => (area = '') });
    if (plugin) out.push({ key: 'plugin', label: `${t('admin.devices.integration')}: ${pluginName(plugin)}`, remove: () => (plugin = '') });
    if (displayType) out.push({ key: 'type', label: `${t('admin.devices.type')}: ${typeLabel(displayType)}`, remove: () => (displayType = '') });
    if (status) out.push({ key: 'status', label: `${t('admin.devices.status')}: ${t(`admin.devices.status_${status}`)}`, remove: () => (status = '') });
    if (problemsOnly) out.push({ key: 'problems', label: t('admin.devices.filter_problems'), remove: () => (problemsOnly = false) });
    if (withSuggestion) out.push({ key: 'suggestion', label: t('admin.devices.filter_suggestion'), remove: () => (withSuggestion = false) });
    return out;
  });
  const resetFilters = () => {
    area = plugin = displayType = status = '';
    problemsOnly = withSuggestion = false;
  };

  // Devices and their properties first, the room last (owner's wish).
  const columns = [
    { key: 'name', label: t('admin.devices.device'), sortable: true, value: (d: AdminDevice) => displayName(d.name) },
    { key: 'type', label: t('admin.devices.type'), sortable: true, value: (d: AdminDevice) => typesOf(d).map(typeLabel).join(', ') },
    { key: 'caps', label: t('admin.devices.capabilities'), sortable: true, value: (d: AdminDevice) => d.capabilities.length },
    { key: 'plugin', label: t('admin.devices.integration'), sortable: true, value: (d: AdminDevice) => pluginsOf(d).map(pluginName).join(', ') },
    {
      key: 'availability',
      label: t('admin.devices.availability_title'),
      sortable: true,
      value: availText,
      // Problems first when sorting up: unavailable, partial, unknown, available.
      sortValue: (d: AdminDevice) => ['unavailable', 'partial', 'unknown', 'available'].indexOf(d.availability)
    },
    // A mobile device without a room shows none (it moves with its person).
    { key: 'area', label: t('admin.devices.area'), sortable: true, value: (d: AdminDevice) => roomOf(d) || (isMobile(d) ? '' : t('devices.no_area')), sortValue: (d: AdminDevice) => Math.min(rankArea(d.area_id), Number.MAX_SAFE_INTEGER) }
  ];

  const href = (d: AdminDevice) => `/admin/devices/${encodeURIComponent(d.id)}`;

</script>

<svelte:head><title>{t('admin.devices.title')}</title></svelte:head>

<AdminTabs />
<div class="page-head">
  <h1 class="page-title">{t('admin.devices.title')}</h1>
  <div class="actions">
    <LinkButton href="/admin/merge">{t('admin.devices.merge_action')}</LinkButton>
  </div>
</div>
{#if plugin}
  <section class="integration" aria-label={t('admin.devices.integration')}>
    <h2>{pluginName(plugin)}</h2>
    <div class="integration-actions">
      {#each integrationPages as pg (pg.id)}
        <LinkButton href={`/p/${encodeURIComponent(plugin)}/${encodeURIComponent(pg.id)}`}>{localized(pg.title, $locale) || pg.id}</LinkButton>
      {/each}
      {#if !builtinIntegration(plugin)}
        <LinkButton href={`/admin/plugins/${encodeURIComponent(plugin)}`}><Icon path={mdiCogOutline} size="1.1rem" /> {t('admin.devices.integration_settings')}</LinkButton>
      {/if}
    </div>
  </section>
{/if}
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

<FilterBar bind:query placeholder={t('admin.search.devices')} {chips} onreset={resetFilters} id="device-filters">
  <label class="field">
    <span>{t('admin.devices.area')}</span>
    <select bind:value={area}>
      <option value="">{t('admin.devices.all')}</option>
      <option value="-">{t('devices.no_area')}</option>
      <AreaOptions {areas} {floors} />
    </select>
  </label>
  <label class="field">
    <span>{t('admin.devices.integration')}</span>
    <select bind:value={plugin}>
      <option value="">{t('admin.devices.all')}</option>
      {#each usedPlugins as p (p)}<option value={p}>{pluginName(p)}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('admin.devices.type')}</span>
    <select bind:value={displayType}>
      <option value="">{t('admin.devices.all')}</option>
      {#each usedTypes as dt (dt)}<option value={dt}>{typeLabel(dt)}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('admin.devices.status')}</span>
    <select bind:value={status}>
      <option value="">{t('admin.devices.all')}</option>
      <option value="active">{t('admin.devices.status_active')}</option>
      <option value="disabled">{t('admin.devices.status_disabled')}</option>
    </select>
  </label>
  <label class="field inline"><input type="checkbox" bind:checked={problemsOnly} /> {t('admin.devices.filter_problems')}</label>
  <label class="field inline"><input type="checkbox" bind:checked={withSuggestion} /> {t('admin.devices.filter_suggestion')}</label>
</FilterBar>

{#snippet card(d: AdminDevice)}
  {@const types = typesOf(d).map(typeLabel)}
  <div class="dcard">
    <div class="dhead">
      <span class="dmain">
        <Icon path={iconPath(null, autoDeviceType(d.capabilities))} size="1.5rem" />
        <a class="dname" href={href(d)}>{displayName(d.name)}</a>
        {#if d.disabled}<Badge text={t('admin.devices.disabled_badge')} />{/if}
      </span>
      {#if !d.disabled}
        <span class="state {d.availability}" title={availHint(d)}><span class="dot" aria-hidden="true"></span>{availText(d)}</span>
      {/if}
    </div>
    {#if subline(d)}<div class="meta dsub">{subline(d)}</div>{/if}
    {#if suggested.has(d.id)}<div class="meta dsub">{t('admin.devices.has_suggestion')}</div>{/if}
    <div class="dtags">
      {#each types.slice(0, MAX_CHIPS) as label (label)}<span class="chip">{label}</span>{/each}
      {#if types.length > MAX_CHIPS}<span class="chip more" title={types.slice(MAX_CHIPS).join(', ')}>+{types.length - MAX_CHIPS}</span>{/if}
      <span class="meta">{d.capabilities.length === 1 ? t('admin.devices.capability_count_one') : t('admin.devices.capability_count', { count: d.capabilities.length })}</span>
    </div>
  </div>
{/snippet}

{#if loaded}
  <DataTable {columns} {rows} rowKey={(d) => d.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.devices.title')} rowHref={href} {card} filtered={devices.some((d) => !d.is_group)} onreset={() => { resetFilters(); query = ''; }}>
    {#snippet cell(d, col, text)}
      {#if col.key === 'name'}
        <span class="name">
          <Icon path={iconPath(null, autoDeviceType(d.capabilities))} size="1.25rem" />
          <a href={href(d)}>{text}</a>
          {#if d.disabled}<Badge text={t('admin.devices.disabled_badge')} />{/if}
          {#if suggested.has(d.id)}<span class="meta">· {t('admin.devices.has_suggestion')}</span>{/if}
        </span>
      {:else if col.key === 'plugin'}
        <span class="integs">
          {#each pluginsOf(d) as id (id)}
            {@const info = integrationOf(id)}
            <span class="integ"><PluginLogo logoUrl={info.logoUrl} fallback={info.icon} color={tileColor(id)} size={1.5} />{info.name}</span>
          {/each}
        </span>
      {:else if col.key === 'area' && text === t('devices.no_area')}
        <span class="meta">{text}</span>
      {:else if col.key === 'availability' && d.disabled}
        <span class="meta">–</span>
      {:else if col.key === 'availability'}
        <span class="avail" class:bad={d.availability === 'unavailable'} title={availHint(d)}><Icon path={AVAIL_ICON[d.availability] ?? mdiHelpCircleOutline} size="1.1rem" />{text}</span>
      {:else}
        {text}
      {/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}


<style>
  .name,
  .avail,
  .integ {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  /* Phone card: icon + name and the state on top, integration · room below, type chips and the number of functions last. */
  .dcard {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
  }
  .dhead {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    /* the state badge moves to the line below when name and badge do not fit side by side */
    flex-wrap: wrap;
    gap: var(--space-2) var(--space-3);
  }
  /* icon left, the name takes the rest of the width (and wraps there, never below the icon) */
  .dmain {
    display: flex;
    align-items: center;
    flex-wrap: nowrap;
    gap: var(--space-2);
    min-width: 0;
    max-width: 100%;
  }
  .dmain > :global(svg) {
    flex: none;
  }
  .dname {
    flex: 0 1 auto;
    min-width: 0;
    font-size: var(--font-size-l);
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .dsub {
    margin: 0;
  }
  .state {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    padding: 2px var(--space-2);
    border-radius: 999px;
    border: 1px solid var(--color-border);
    font-size: var(--font-size-s);
    white-space: nowrap;
  }
  .state .dot {
    width: 0.55rem;
    height: 0.55rem;
    border-radius: 50%;
    background: var(--color-text-muted);
  }
  .state.available .dot {
    background: var(--color-ok);
  }
  .state.partial .dot {
    background: var(--color-warn);
  }
  .state.unavailable {
    color: var(--color-problem);
  }
  .state.unavailable .dot {
    background: var(--color-problem);
  }
  .dtags {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1) var(--space-2);
  }
  .chip {
    padding: 1px var(--space-2);
    border-radius: 999px;
    background: color-mix(in srgb, var(--color-text) 7%, transparent);
    font-size: var(--font-size-s);
  }
  .integs {
    display: inline-flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-3);
  }
  .avail.bad {
    color: var(--color-problem);
  }
  /* The integration filtered by (from Integrationen): its name, pages and settings. */
  .integration {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-4);
    margin-bottom: var(--space-4);
    padding: var(--space-3) var(--space-4);
    border-radius: var(--radius-l);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-1);
  }
  .integration h2 {
    margin: 0;
    font-size: 1.1rem;
  }
  .integration-actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
</style>
