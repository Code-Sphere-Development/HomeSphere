<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { locale, t } from '$lib/i18n';
  import HubList from '$lib/components/hub/HubList.svelte';
  import { legacySettingsPath, settingsIntegrations, settingsRoot } from '$lib/components/settings/sections';
  import { app } from '$lib/stores/app';

  /**
   * The settings: their pages as a list. An old link to a section
   * (/settings#s-clients) opens its page. Users who are not administrators
   * also find the plugin pages they may use here (administrators: in the
   * Verwaltung).
   */
  const root = $derived(settingsRoot());
  const integrations = $derived($app.me?.is_admin ? [] : settingsIntegrations($app.plugins, $locale));
  $effect(() => {
    const target = legacySettingsPath(page.url.hash);
    if (target) void goto(target, { replaceState: true });
  });
</script>

<svelte:head><title>{t('nav.settings')}</title></svelte:head>

<div class="hub-page">
  {#if !legacySettingsPath(page.url.hash)}
    <h1 class="page-title">{root.label}</h1>
    <HubList items={root.children ?? []} label={root.label} />
    {#if integrations.length > 0}
      <h2 class="section-title">{t('settings.integrations')}</h2>
      <HubList items={integrations} label={t('settings.integrations')} />
    {/if}
  {/if}
</div>

<style>
  .section-title {
    margin: var(--space-6) 0 var(--space-3);
    font-size: var(--font-size-l);
  }
</style>
