<script lang="ts">
  import { page } from '$app/state';
  import { buildAdminTree, findList } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';
  import HubList from '$lib/components/hub/HubList.svelte';

  /** The Integrationen tab: the plugins with pages (not the network plugins); each opens its page or its list of pages. */
  const node = $derived(findList(buildAdminTree($app.plugins, $locale), page.url.pathname));
</script>

<svelte:head><title>{t('hub.areas.integrations')}</title></svelte:head>

<AdminTabs />
<h1 class="page-title">{t('hub.areas.integrations')}</h1>
{#if node?.children?.length}
  <HubList items={node.children} label={t('hub.areas.integrations')} />
{:else}
  <p class="meta">{t('hub.no_integrations')}</p>
{/if}
