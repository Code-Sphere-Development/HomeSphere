<script lang="ts">
  import { onMount } from 'svelte';
  import { buildAdminTree } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import { marketUpdates } from '$lib/market';
  import { reloadSystemUpdate, systemUpdateAvailable } from '$lib/systemUpdate';
  import { reloadUpdates } from '$lib/updates';
  import HubList from '$lib/components/hub/HubList.svelte';
  import UpdatesBanner from '$lib/components/admin/UpdatesBanner.svelte';

  /** How often the open page looks for updates again (the server checks every 6 hours). */
  const RELOAD_MS = 10 * 60 * 1000;

  /** The Verwaltung: its areas as a list; each opens its page or its own list. */
  const root = $derived(buildAdminTree($app.plugins, $locale, { market_updates: $marketUpdates, system_update: $systemUpdateAvailable }));

  // Opening the page and every ten minutes while it is open: not just once per app start.
  const reload = () => {
    if (!$app.me?.is_admin) return;
    void reloadUpdates($locale);
    void reloadSystemUpdate();
  };
  onMount(() => {
    reload();
    const timer = setInterval(reload, RELOAD_MS);
    return () => clearInterval(timer);
  });
</script>

<svelte:head><title>{t('nav.admin')}</title></svelte:head>

<div class="hub-page">
  <h1 class="page-title">{root.label}</h1>
  <UpdatesBanner />
  <HubList items={root.children ?? []} label={root.label} />
</div>
