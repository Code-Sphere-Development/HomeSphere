<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { groupProblems } from '$lib/health';
  import { formatBytes, label } from '$lib/admin/format';
  import { problemDetail, problemKey, problemSubject, type Problem } from '$lib/admin/health';
  import { listAreasWithFloors, listDevices, type AdminArea, type AdminDevice } from '$lib/admin/types';
  import type { Floor } from '$lib/floors';
  import { formatDate, formatNumber, locale, t } from '$lib/i18n';
  import { localized, type LocalizedText } from '$lib/plugins';
  import { errorMessage } from '$lib/errors';
  import ProblemMembers from '$lib/components/ProblemMembers.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import DevicesByRoom from '$lib/components/admin/DevicesByRoom.svelte';

  interface PluginHealth {
    id: string;
    name?: LocalizedText;
    enabled: boolean;
    status: string;
    last_error: string;
    restarts_24h: number;
    updated_at: string | null;
  }
  interface Report {
    status: string;
    checked_at: string | null;
    problems: Problem[];
    plugins?: PluginHealth[];
    resources?: { disk_free_bytes: number; disk_total_bytes: number; memory_bytes: number; db_bytes: number };
    figures?: {
      available_ratio: number;
      capabilities: Record<string, number>;
      by_area: { area_id: string; devices: number }[];
      by_plugin: { plugin_id: string; devices: number }[];
      daily: { day: string; available_ratio: number; problems: number }[];
    };
  }

  let report = $state<Report | null>(null);
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let error = $state('');

  async function load() {
    try {
      let rooms;
      [report, devices, rooms] = await Promise.all([request<Report>('GET', '/health'), listDevices(), listAreasWithFloors()]);
      ({ areas, floors } = rooms);
      error = '';
    } catch (e) {
      error = errorMessage(e);
    }
  }
  async function reloadDevices() {
    try {
      devices = await listDevices();
    } catch (e) {
      error = errorMessage(e);
    }
  }
  onMount(load);

  const percent = (r: number) => formatNumber(r, { style: 'percent', maximumFractionDigits: 1 });
  const deviceName = (id?: string) => devices.find((d) => d.id === id)?.name ?? '';
  const pluginName = (id: string) => localized(report?.plugins?.find((p) => p.id === id)?.name, $locale) || id;

  const problemCols = [
    { key: 'severity', label: t('admin.health.severity'), sortable: true, value: (p: Problem) => label('health.severity', p.severity), sortValue: (p: Problem) => [p.severity === 'problem' ? 0 : 1, Date.parse(p.since)] },
    { key: 'kind', label: t('admin.health.kind'), sortable: true, value: (p: Problem) => label('health.kinds', p.kind) },
    { key: 'subject', label: t('admin.health.subject'), sortable: true, value: (p: Problem) => problemSubject(p, deviceName, pluginName) },
    { key: 'detail', label: t('admin.health.detail'), sortable: true, value: (p: Problem) => problemDetail(p, t, pluginName) },
    { key: 'since', label: t('admin.health.since'), sortable: true, value: (p: Problem) => formatDate(new Date(p.since)), sortValue: (p: Problem) => Date.parse(p.since) }
  ];
  const uid = $props.id();
  const capName = (id?: string) => devices.flatMap((d) => d.capabilities).find((c) => c.id === id)?.name || id || '';
  const pluginCols = [
    { key: 'id', label: t('admin.plugins.name'), sortable: true, value: (p: PluginHealth) => pluginName(p.id) },
    { key: 'status', label: t('admin.plugins.status'), sortable: true, value: (p: PluginHealth) => label('admin.plugins.statuses', p.status) },
    { key: 'restarts', label: t('admin.plugins.restarts'), sortable: true, value: (p: PluginHealth) => p.restarts_24h },
    { key: 'error', label: t('admin.plugins.last_error'), value: (p: PluginHealth) => p.last_error }
  ];
  const dailyCols = [
    { key: 'day', label: t('admin.health.day'), sortable: true },
    { key: 'ratio', label: t('admin.health.available'), sortable: true, value: (d: { available_ratio: number }) => percent(d.available_ratio), sortValue: (d: { available_ratio: number }) => d.available_ratio },
    { key: 'problems', label: t('admin.health.problems'), sortable: true }
  ];
  const pluginCountCols = [
    { key: 'plugin_id', label: t('admin.plugins.name'), sortable: true },
    { key: 'devices', label: t('admin.devices.title'), sortable: true }
  ];
</script>

<svelte:head><title>{t('admin.health.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.health.title')}</h1>
{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if report}
  <p data-status={report.status}>
    <strong>{label('health.status', report.status)}</strong>
    {#if report.checked_at}<span class="meta">({t('health.checked_at', { time: formatDate(new Date(report.checked_at)) })})</span>{/if}
  </p>

  <h2>{t('admin.health.platform_problems')}</h2>
  <DataTable columns={problemCols} rows={groupProblems(report.problems)} rowKey={problemKey} defaultSort={{ key: 'severity', dir: 'asc' }} caption={t('admin.health.platform_problems')} empty={t('health.no_problems')}>
    {#snippet cell(p, col, text)}
      {text}
      {#if col.key === 'detail' && p.count > 1}<ProblemMembers members={p.members} name={capName} id={`${uid}-pm-${[...problemKey(p)].map((c) => c.charCodeAt(0).toString(16)).join('')}`} />{/if}
    {/snippet}
  </DataTable>

  {#if report.plugins}
    <h2>{t('admin.plugins.title')}</h2>
    <DataTable columns={pluginCols} rows={report.plugins} rowKey={(p) => p.id} defaultSort={{ key: 'id', dir: 'asc' }} caption={t('admin.plugins.title')} />
  {/if}

  {#if report.resources}
    <h2>{t('admin.health.resources')}</h2>
    <ul class="resources">
      <li class="card">
        <h3>{t('admin.health.disk')}</h3>
        <p class="figure">{t('admin.health.disk_value', { free: formatBytes(report.resources.disk_free_bytes), total: formatBytes(report.resources.disk_total_bytes) })}</p>
      </li>
      <li class="card">
        <h3>{t('admin.health.memory')}</h3>
        <p class="figure">{formatBytes(report.resources.memory_bytes)}</p>
      </li>
      <li class="card">
        <h3>{t('admin.health.db')}</h3>
        <p class="figure">{formatBytes(report.resources.db_bytes)}</p>
      </li>
    </ul>
  {/if}

  {#if report.figures}
    <h2>{t('admin.health.figures')}</h2>
    <p>{t('admin.health.available_now')}: <strong>{percent(report.figures.available_ratio)}</strong></p>
    <dl class="facts">
      {#each Object.entries(report.figures.capabilities).sort(([a], [b]) => a.localeCompare(b)) as [type, n] (type)}
        <dt>{label('display_types', type)}</dt>
        <dd>{n}</dd>
      {/each}
    </dl>
    <h3>{t('admin.health.by_area')}</h3>
    <DevicesByRoom {devices} {areas} {floors} {pluginName} onchanged={reloadDevices} />
    <h3>{t('admin.health.by_plugin')}</h3>
    <DataTable columns={pluginCountCols} rows={report.figures.by_plugin} rowKey={(a) => a.plugin_id} defaultSort={{ key: 'devices', dir: 'desc' }} caption={t('admin.health.by_plugin')} />
    <h3>{t('admin.health.daily')}</h3>
    <DataTable columns={dailyCols} rows={report.figures.daily} rowKey={(d) => d.day} defaultSort={{ key: 'day', dir: 'desc' }} caption={t('admin.health.daily')} />
  {/if}
{:else if !error}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  h2 {
    font-size: 1.15rem;
    margin: 1.4rem 0 0.5rem;
  }
  h3 {
    font-size: 1rem;
    margin: 1rem 0 0.4rem;
  }
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.2rem 1rem;
    margin: 0;
  }
  dd {
    margin: 0;
  }
  .resources {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(12rem, 1fr));
    gap: var(--space-3, 0.75rem);
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .resources h3 {
    margin: 0 0 0.3rem;
    font-size: var(--font-size-s, 0.9rem);
    font-weight: 600;
    color: var(--color-text-muted);
  }
  .figure {
    margin: 0;
    font-size: 1.3rem;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
</style>
