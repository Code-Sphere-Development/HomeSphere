<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { locale, t } from '$lib/i18n';
  import { reloadPlugins } from '$lib/stores/app';
  import { reloadUpdates } from '$lib/updates';
  import { onMarketChanged } from '$lib/ws';
  import {
    canRollback,
    listInstalledPackages,
    marketError,
    packageHref,
    packageName,
    removePackage,
    rollbackPackage,
    sortInstalled,
    needsAttention,
    rollbackLabel,
    updatePackage,
    type InstalledPackage
  } from '$lib/market';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Badge from '$lib/components/market/Badge.svelte';
  import PackageIcon from '$lib/components/market/PackageIcon.svelte';
  import RemoveDialog from '$lib/components/market/RemoveDialog.svelte';
  import { MarketRunner, stepText } from '$lib/components/market/runner.svelte';

  /**
   * The packages installed from the marketplace: those with an update
   * first, then by name. One click per package — deliberately no "update
   * all", as there is no backup before an update.
   */
  let { pollMs = 1000 }: { pollMs?: number } = $props();
  const ctl = new AbortController();
  // svelte-ignore state_referenced_locally
  const runner = new MarketRunner(ctl.signal, pollMs);
  let rows = $state<InstalledPackage[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let running = $state(''); // key of the row whose job runs
  let removing = $state<InstalledPackage | null>(null);

  const key = (p: InstalledPackage) => `${p.type}/${p.id}`;

  async function load() {
    try {
      const list = await listInstalledPackages();
      if (ctl.signal.aborted) return;
      rows = sortInstalled(list, $locale);
      error = '';
    } catch (e) {
      if (!ctl.signal.aborted) error = marketError(e);
    }
    loaded = true;
  }

  let off: (() => void) | undefined;
  onMount(() => {
    void load();
    off = onMarketChanged(() => {
      if (!runner.busy) void load();
    });
  });
  onDestroy(() => {
    off?.();
    ctl.abort();
  });

  async function run(p: InstalledPackage, start: () => Promise<string>) {
    running = key(p);
    const ok = await runner.run(start);
    running = '';
    if (ctl.signal.aborted) return;
    await load();
    void reloadUpdates($locale);
    if (ok && p.type === 'plugin') void reloadPlugins();
  }

  const stateText = (s: string) => {
    const k = `market.installed.states.${s}`;
    const v = t(k);
    return v === k ? s : v;
  };
  const name = (p: InstalledPackage) => packageName(p, $locale);
  const columns = [
    { key: 'name', label: t('market.installed.name'), sortable: true, value: name },
    { key: 'type', label: t('market.installed.type'), sortable: true, value: (p: InstalledPackage) => t(`market.type.${p.type}`) },
    { key: 'version', label: t('market.installed.version'), value: (p: InstalledPackage) => p.version },
    { key: 'source', label: t('market.installed.source'), sortable: true, value: (p: InstalledPackage) => p.source_name || p.source },
    {
      key: 'status',
      label: t('market.installed.status'),
      sortable: true,
      value: (p: InstalledPackage) => stateText(p.state),
      // As sortInstalled: needing attention first (needsAttention), then by name.
      sortValue: (p: InstalledPackage) => [needsAttention(p) ? 0 : 1, name(p).toLocaleLowerCase($locale)]
    }
  ];
</script>

<svelte:head><title>{t('market.installed.title')}</title></svelte:head>

<h1 class="page-title">{t('market.installed.title')}</h1>
<p class="meta intro">{t('market.installed.one_by_one')}</p>
{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if runner.error}<p class="error" role="alert">{runner.error}</p>{/if}

{#if loaded}
  <DataTable {columns} {rows} rowKey={key} defaultSort={{ key: 'status', dir: 'asc' }} caption={t('market.installed.title')} empty={t('market.installed.empty')}>
    {#snippet cell(p, col, text)}
      {#if col.key === 'name'}
        <span class="name">
          <PackageIcon src={p.icon} type={p.type} size={1.75} />
          <a href={packageHref(p)}>{text}</a>
        </span>
      {:else if col.key === 'version'}
        {text}{#if p.update_available}{' → '}<strong>{p.update_version}</strong>{/if}
      {:else if col.key === 'status'}
        <span class="badges">
          <Badge text={text} tone={p.state === 'failed' ? 'problem' : p.state === 'installed' ? 'ok' : 'neutral'} />
          {#if p.update_available}<Badge tone="accent" text={t('market.status.update')} />{/if}
          {#if p.crashing}<Badge tone="problem" text={t('market.installed.crashing')} />{/if}
        </span>
        {#if p.crashing}<span class="meta block">{t('market.installed.crashing_hint')}</span>{/if}
        {#if p.state === 'failed' && p.error}<span class="error block">{p.error}</span>{/if}
        {#if running === key(p)}<span class="meta block" role="status">{t('market.job.running', { step: stepText(runner.step) })}</span>{/if}
      {:else}
        {text}
      {/if}
    {/snippet}
    {#snippet actions(p)}
      {#if p.update_available}
        <button type="button" disabled={runner.busy} onclick={() => run(p, () => updatePackage(p.type, p.id, p.update_version))}
          >{t('market.actions.update_to', { version: p.update_version })}</button
        >
      {/if}
      {#if canRollback(p)}
        <button type="button" class:secondary={!p.crashing} disabled={runner.busy} onclick={() => run(p, () => rollbackPackage(p.type, p.id))}
          >{rollbackLabel(p)}</button
        >
      {/if}
      <button type="button" class="danger" disabled={runner.busy} onclick={() => (removing = p)}>{t('market.actions.remove')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if removing}
  {@const p = removing}
  <RemoveDialog
    name={name(p)}
    type={p.type}
    onconfirm={(purge) => {
      removing = null;
      void run(p, () => removePackage(p.type, p.id, purge));
    }}
    oncancel={() => (removing = null)}
  />
{/if}

<style>
  .intro {
    margin: calc(-1 * var(--space-2)) 0 var(--space-3);
  }
  .name {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    font-weight: 600;
  }
  .badges {
    display: inline-flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .block {
    display: block;
    margin-top: var(--space-1);
  }
</style>
