<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { label } from '$lib/admin/format';
  import { formatDate, locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { localized, type LocalizedText } from '$lib/plugins';
  import { reloadPlugins } from '$lib/stores/app';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import { listSourcesOrNone, originLabel, type MarketSource } from '$lib/market';

  interface AdminPlugin {
    id: string;
    name: LocalizedText;
    version: string;
    builtin: boolean;
    origin: string;
    market_source: string;
    enabled: boolean;
    status: string;
    last_error: string;
    restarts_24h: number;
    updated_at: string | null;
    has_config: boolean;
  }

  let plugins = $state<AdminPlugin[]>([]);
  let sources = $state<MarketSource[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [list, srcs] = await Promise.all([
        request<{ plugins: AdminPlugin[] }>('GET', '/admin/plugins'),
        listSourcesOrNone().catch(() => [] as MarketSource[]) // only for the source names
      ]);
      plugins = list.plugins;
      sources = srcs;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const pname = (p: AdminPlugin) => localized(p.name, $locale) || p.id;
  // Only origins outside the supported channels are worth a word: bundled
  // plugins and those from an official source stay blank. The status column
  // already says "deaktiviert", so there is no separate enabled column.
  const unofficialOrigin = (p: AdminPlugin) => {
    if (p.origin === 'bundled') return '';
    if (p.origin === 'market' && sources.find((x) => x.id === p.market_source)?.official) return '';
    return originLabel(p.origin, p.market_source, sources);
  };

  const columns = [
    { key: 'name', label: t('admin.plugins.name'), sortable: true, value: pname },
    { key: 'version', label: t('admin.plugins.version'), sortable: true },
    { key: 'origin', label: t('market.origin.column'), sortable: true, value: unofficialOrigin },
    { key: 'status', label: t('admin.plugins.status'), sortable: true, value: (p: AdminPlugin) => label('admin.plugins.statuses', p.status) },
    { key: 'restarts', label: t('admin.plugins.restarts'), sortable: true, value: (p: AdminPlugin) => p.restarts_24h },
    { key: 'error', label: t('admin.plugins.last_error'), value: (p: AdminPlugin) => p.last_error },
    { key: 'updated', label: t('admin.plugins.updated'), value: (p: AdminPlugin) => (p.updated_at ? formatDate(new Date(p.updated_at)) : '') }
  ];

  async function toggle(p: AdminPlugin) {
    const ok = await act.run(() => request('POST', `/admin/plugins/${encodeURIComponent(p.id)}/${p.enabled ? 'disable' : 'enable'}`));
    if (ok) {
      await load();
      void reloadPlugins();
    }
  }
</script>

<svelte:head><title>{t('admin.plugins.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.plugins.title')}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={plugins} rowKey={(p) => p.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.plugins.title')}>
    {#snippet actions(p)}
      <button type="button" class="secondary" disabled={act.busy} onclick={() => (p.enabled ? confirm.ask(t('admin.plugins.confirm_disable', { name: pname(p) }), () => toggle(p), t('admin.plugins.disable')) : toggle(p))}>{p.enabled ? t('admin.plugins.disable') : t('admin.plugins.enable')}</button>
      {#if p.has_config}<a class="btn secondary" href={`/admin/plugins/${encodeURIComponent(p.id)}`}>{t('admin.plugins.configure')}</a>{/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<ConfirmHost c={confirm} />
