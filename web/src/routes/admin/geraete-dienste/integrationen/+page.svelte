<script lang="ts">
  import { page } from '$app/state';
  import { buildAdminTree, findList, integrationDevicesHref } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';
  import HubList from '$lib/components/hub/HubList.svelte';
  import AddDeviceDialog from '$lib/components/admin/AddDeviceDialog.svelte';

  /**
   * The Integrationen tab: every plugin; each opens the list of its devices
   * (Geräte, filtered by the integration), which links to its settings and
   * pages. The admin tree keeps the plugin pages (their back links).
   */
  const node = $derived(findList(buildAdminTree($app.plugins, $locale), page.url.pathname));
  const items = $derived(
    (node?.children ?? []).map(({ children: _, ...c }) => ({
      ...c,
      href: integrationDevicesHref(c.id),
      description: t('hub.desc.integration_devices')
    }))
  );
  // The central way to add a device: a dialog of the integrations that can.
  let adding = $state(false);
</script>

<svelte:head><title>{t('hub.areas.integrations')}</title></svelte:head>

<AdminTabs />
<div class="page-head">
  <h1 class="page-title">{t('hub.areas.integrations')}</h1>
  <div class="actions">
    <button type="button" onclick={() => (adding = true)}>{t('admin.add_device.button')}</button>
  </div>
</div>
{#if items.length}
  <HubList {items} label={t('hub.areas.integrations')} />
{:else}
  <p class="meta">{t('hub.no_integrations')}</p>
{/if}

{#if adding}<AddDeviceDialog oncancel={() => (adding = false)} />{/if}
