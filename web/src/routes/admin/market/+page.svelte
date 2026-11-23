<script module lang="ts">
  import type { PackageSort, PackageType } from '$lib/market';

  // The filter survives a visit to a package page (and its back link).
  const last: { type: PackageType | ''; q: string; sort: PackageSort } = { type: '', q: '', sort: 'name' };
</script>

<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { page } from '$app/state';
  import { locale, t } from '$lib/i18n';
  import { onMarketChanged } from '$lib/ws';
  import { listPackages, listSourcesOrNone, marketError, marketUpdates, PACKAGE_TYPES, sortPackages, type MarketPackage } from '$lib/market';
  import Badge from '$lib/components/market/Badge.svelte';
  import LinkButton from '$lib/components/LinkButton.svelte';
  import PackageCard from '$lib/components/market/PackageCard.svelte';

  /**
   * The marketplace: the packages of all active sources (filter by type,
   * search over name, summary and author, sort, default Name A–Z). The
   * installed packages and the sources are pages of their own (head
   * actions); a package opens its page.
   */
  // A link may ask for one type (?type=plugin, from "Gerät hinzufügen").
  const asked = page.url.searchParams.get('type');
  let type = $state<PackageType | ''>(PACKAGE_TYPES.includes(asked as PackageType) ? (asked as PackageType) : last.type);
  let q = $state(last.q);
  let sort = $state<PackageSort>(last.sort);
  let packages = $state<MarketPackage[]>([]);
  let activeSources = $state(0);
  let loaded = $state(false);
  let error = $state('');
  let seq = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  $effect(() => {
    last.type = type;
    last.q = q;
    last.sort = sort;
  });

  async function load() {
    const my = ++seq;
    try {
      const [list, sources] = await Promise.all([listPackages({ type, q }), listSourcesOrNone()]);
      if (my !== seq) return;
      packages = list;
      activeSources = sources.filter((s) => s.enabled).length;
      error = '';
    } catch (e) {
      if (my === seq) error = marketError(e);
    }
    loaded = true;
  }

  // Search waits for a short pause in typing; the type filter loads at once.
  function onSearch() {
    clearTimeout(timer);
    timer = setTimeout(load, 250);
  }

  let off: (() => void) | undefined;
  onMount(() => {
    void load();
    off = onMarketChanged(() => void load());
  });
  onDestroy(() => {
    off?.();
    clearTimeout(timer);
    seq++;
  });

  // The core sorts the same way; re-sorting here makes the sort switch instant.
  const shown = $derived(sortPackages(packages, sort, $locale));
</script>

<svelte:head><title>{t('market.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('market.title')}</h1>
  <div class="actions">
    <LinkButton href="/admin/market/installed">
      {t('market.browse.installed')}
      {#if $marketUpdates > 0}<Badge tone="accent" text={$marketUpdates === 1 ? t('market.update_one') : t('market.updates', { n: $marketUpdates })} />{/if}
    </LinkButton>
    <LinkButton href="/admin/market/sources">{t('market.browse.sources')}</LinkButton>
  </div>
</div>

<div class="filters" role="search">
  <label class="field search">
    <span>{t('market.browse.search')}</span>
    <input type="search" bind:value={q} oninput={onSearch} placeholder={t('market.browse.search_placeholder')} maxlength="200" />
  </label>
  <label class="field">
    <span>{t('market.browse.type')}</span>
    <select bind:value={type} onchange={load}>
      <option value="">{t('market.browse.all')}</option>
      {#each PACKAGE_TYPES as ty (ty)}<option value={ty}>{t(`market.types.${ty}`)}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('market.browse.sort')}</span>
    <select bind:value={sort}>
      <option value="name">{t('market.sorts.name')}</option>
      <option value="rating">{t('market.sorts.rating')}</option>
      <option value="updated">{t('market.sorts.updated')}</option>
    </select>
  </label>
</div>

{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if activeSources === 0 && packages.length === 0}
  <p class="card empty">{t('market.browse.no_sources')} <a href="/admin/market/sources">{t('market.browse.sources')}</a></p>
{:else if shown.length === 0}
  <p class="meta">{t('market.browse.empty')}</p>
{:else}
  <p class="meta count" aria-live="polite">{shown.length === 1 ? t('market.browse.count_one') : t('market.browse.count', { n: shown.length })}</p>
  <ul class="grid" aria-label={t('market.browse.list')}>
    {#each shown as p (`${p.source}/${p.type}/${p.id}`)}
      <li><PackageCard pkg={p} /></li>
    {/each}
  </ul>
{/if}

<style>
  .filters {
    display: grid;
    grid-template-columns: minmax(12rem, 1fr) auto auto;
    gap: var(--space-3);
    align-items: end;
    max-width: 52rem; /* the gap below: the shared one of .filters (layout) */
  }
  @media (max-width: 600px) {
    .filters {
      grid-template-columns: 1fr 1fr;
    }
    .search {
      grid-column: 1 / -1;
    }
  }
  .count {
    margin: 0 0 var(--space-2);
  }
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(17rem, 1fr));
    gap: var(--space-3);
  }
  .grid > li {
    display: grid;
  }
  .empty {
    max-width: 44rem;
  }
</style>
