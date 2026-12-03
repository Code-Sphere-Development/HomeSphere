<script lang="ts">
  import type { Snippet } from 'svelte';
  import { page } from '$app/state';
  import { ADMIN_AREAS } from '$lib/admin/sections';
  import { t } from '$lib/i18n';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';

  let { children }: { children: Snippet } = $props();

  /**
   * The Marktplatz: one page with the tabs Installiert · Entdecken · Quellen.
   * Title and tab row show on the three tabs only; a package page below
   * Entdecken has its own heading and leads back with the back link.
   */
  const tabs = ADMIN_AREAS.find((a) => a.id === 'marketplace')!.pages.map((p) => p.href);
  const onTab = $derived(tabs.includes(page.url.pathname));
</script>

{#if onTab}
  <h1 class="page-title">{t('market.title')}</h1>
  <AdminTabs areaId="marketplace" />
{/if}
{@render children()}
