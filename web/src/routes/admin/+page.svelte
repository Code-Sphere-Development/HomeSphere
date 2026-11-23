<script lang="ts">
  import { goto } from '$app/navigation';
  import { buildAdminNav } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app, formFactor } from '$lib/stores/app';
  import SectionList from '$lib/components/hub/SectionList.svelte';

  /**
   * The Verwaltung hub page. Desktop: the grouped list stands beside every
   * page, so this opens the first one. Tablet/phone: the grouped list.
   */
  const groups = $derived(buildAdminNav($app.plugins, $locale));
  $effect(() => {
    if ($formFactor === 'desktop') void goto(groups[0].items[0].href, { replaceState: true });
  });
</script>

<svelte:head><title>{t('nav.admin')}</title></svelte:head>

{#if $formFactor !== 'desktop'}
  <h1 class="page-title">{t('nav.admin')}</h1>
  <SectionList {groups} />
{/if}
