<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { t } from '$lib/i18n';
  import HubList from '$lib/components/hub/HubList.svelte';
  import { legacySettingsPath, settingsRoot } from '$lib/components/settings/sections';

  /** The settings: their pages as a list. An old link to a section (/settings#s-clients) opens its page. */
  const root = $derived(settingsRoot());
  $effect(() => {
    const target = legacySettingsPath(page.url.hash);
    if (target) void goto(target, { replaceState: true });
  });
</script>

<svelte:head><title>{t('nav.settings')}</title></svelte:head>

{#if !legacySettingsPath(page.url.hash)}
  <h1 class="page-title">{root.label}</h1>
  <HubList items={root.children ?? []} label={root.label} />
{/if}
