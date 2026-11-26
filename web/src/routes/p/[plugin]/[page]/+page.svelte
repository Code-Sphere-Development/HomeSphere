<script lang="ts">
  import { page } from '$app/state';
  import PluginPageHost from '$lib/components/PluginPageHost.svelte';
  import { locale, t } from '$lib/i18n';
  import { localized } from '$lib/plugins';
  import { app } from '$lib/stores/app';

  /** A plugin page (see PluginPageHost); only pages the core listed for this user. */
  const pluginId = $derived(page.params.plugin ?? '');
  const pageId = $derived(page.params.page ?? '');
  const plugin = $derived($app.plugins.find((p) => p.plugin_id === pluginId));
  const pluginPage = $derived(plugin?.pages.find((p) => p.id === pageId));
  const title = $derived(pluginPage ? localized(pluginPage.title, $locale) : '');
</script>

<svelte:head><title>{title || t('common.app_name')}</title></svelte:head>

{#if !pluginPage}
  <h1 class="page-title">{t('plugins.not_found_title')}</h1>
  <p>{t('plugins.not_found')}</p>
{:else}
  <h1 class="page-title">{title}</h1>
  <p class="meta">{localized(plugin?.name, $locale)}</p>
  {#key `${pluginId}/${pageId}`}
    <PluginPageHost {pluginId} {pageId} />
  {/key}
{/if}
