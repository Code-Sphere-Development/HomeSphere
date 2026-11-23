<script lang="ts">
  import { locale, t } from '$lib/i18n';
  import { localized } from '$lib/plugins';
  import { packageHref, packageName, packageStatus, type MarketPackage } from '$lib/market';
  import PackageIcon from './PackageIcon.svelte';
  import Stars from './Stars.svelte';
  import StatusBadge from './StatusBadge.svelte';

  /** A package in the browse list: icon, name, type, summary, rating, source and status; opens its page. */
  let { pkg }: { pkg: MarketPackage } = $props();
  const name = $derived(packageName(pkg, $locale));
  const status = $derived(packageStatus(pkg));
</script>

<a class="card pkg" href={packageHref(pkg)}>
  <div class="top">
    <PackageIcon src={pkg.icon} type={pkg.type} size={2.75} />
    <div class="title">
      <span class="name">{name}</span>
      <span class="meta line">{t(`market.type.${pkg.type}`)}{pkg.author ? ` · ${pkg.author}` : ''} <StatusBadge {status} /></span>
    </div>
  </div>
  {#if localized(pkg.summary ?? undefined, $locale)}<p class="summary">{localized(pkg.summary ?? undefined, $locale)}</p>{/if}
  <div class="foot">
    <Stars rating={pkg.rating} />
    <span class="meta source">{t('market.source', { name: pkg.source_name })}</span>
  </div>
</a>

<style>
  .pkg {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    color: var(--color-text);
    text-decoration: none;
    transition: box-shadow 120ms ease-out;
  }
  .pkg:hover {
    box-shadow: var(--shadow-2);
  }
  .top {
    display: flex;
    align-items: flex-start;
    gap: var(--space-3);
  }
  .title {
    min-width: 0;
    flex: 1;
    display: grid;
  }
  .name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .summary {
    margin: 0;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
  }
  .line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1) var(--space-2);
  }
  .foot {
    display: grid;
    gap: var(--space-1);
    margin-top: auto;
  }
  .source {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
