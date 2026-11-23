<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { t } from '$lib/i18n';
  import { formFactor } from '$lib/stores/app';
  import SectionList from '$lib/components/hub/SectionList.svelte';
  import { legacySettingsPath, settingsGroups } from '$lib/components/settings/sections';

  /**
   * The settings hub page. An old link to a section (/settings#endgeraete)
   * opens its page; on the desktop the list stands beside every page, so
   * this opens the first one; tablet/phone: the list.
   */
  const groups = settingsGroups();
  $effect(() => {
    const target = legacySettingsPath(page.url.hash) ?? ($formFactor === 'desktop' ? groups[0].items[0].href : null);
    if (target) void goto(target, { replaceState: true });
  });
</script>

<svelte:head><title>{t('nav.settings')}</title></svelte:head>

{#if $formFactor !== 'desktop' && !legacySettingsPath(page.url.hash)}
  <h1 class="page-title">{t('nav.settings')}</h1>
  <SectionList {groups} />
{/if}
