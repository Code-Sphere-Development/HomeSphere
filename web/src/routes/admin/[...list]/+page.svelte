<script lang="ts">
  import { page } from '$app/state';
  import { buildAdminTree, findList } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import { marketUpdates } from '$lib/market';
  import { systemUpdateAvailable } from '$lib/systemUpdate';
  import HubList from '$lib/components/hub/HubList.svelte';

  /**
   * A list below the Verwaltung (an area such as /admin/benutzer, or a
   * plugin under /admin/integrationen/<plugin> or /admin/netzwerk/<plugin>); the pages themselves keep
   * their own routes, which win over this one.
   */
  const node = $derived(findList(buildAdminTree($app.plugins, $locale, { market_updates: $marketUpdates, system_update: $systemUpdateAvailable }), page.url.pathname));
</script>

<svelte:head><title>{node?.label ?? t('nav.admin')}</title></svelte:head>

<div class="hub-page">
  {#if node}
    <h1 class="page-title">{node.label}</h1>
    <HubList items={node.children ?? []} label={node.label} />
  {:else}
    <h1 class="page-title">{t('hub.not_found_title')}</h1>
    <p><a href="/admin">{t('nav.admin')}</a></p>
  {/if}
</div>
