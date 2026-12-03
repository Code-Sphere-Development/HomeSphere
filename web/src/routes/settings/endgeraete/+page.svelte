<script lang="ts">
  import { t } from '$lib/i18n';
  import ClientSettings from '$lib/components/settings/ClientSettings.svelte';
  import MobileDevices from '$lib/components/settings/MobileDevices.svelte';
</script>

<svelte:head><title>{t('hub.items.clients')}</title></svelte:head>

<h1 class="page-title">{t('hub.items.clients')}</h1>
<div class="settings-page">
  <section class="wide">
    <ClientSettings />
    <MobileDevices />
  </section>
</div>
