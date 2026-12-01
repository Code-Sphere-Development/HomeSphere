<script lang="ts">
  import { buildAdminTree } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import { marketUpdates } from '$lib/market';
  import { systemUpdateAvailable } from '$lib/systemUpdate';
  import HubList from '$lib/components/hub/HubList.svelte';

  /** The Verwaltung: its areas as a list; each opens its page or its own list. */
  const root = $derived(buildAdminTree($app.plugins, $locale, { market_updates: $marketUpdates, system_update: $systemUpdateAvailable }));
</script>

<svelte:head><title>{t('nav.admin')}</title></svelte:head>

<div class="hub-page">
  <h1 class="page-title">{root.label}</h1>
  <HubList items={root.children ?? []} label={root.label} />
</div>
