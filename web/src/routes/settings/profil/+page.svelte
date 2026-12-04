<script lang="ts">
  import { t } from '$lib/i18n';
  import { logout } from '$lib/stores/session';
  import ProfileSettings from '$lib/components/settings/ProfileSettings.svelte';
  import MyPresence from '$lib/components/settings/MyPresence.svelte';
</script>

<svelte:head><title>{t('hub.items.profile')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('hub.items.profile')}</h1>
  <div class="actions"><button class="secondary" onclick={logout}>{t('common.logout')}</button></div>
</div>
<div class="settings-page">
  <section class="wide">
    <ProfileSettings />
    <MyPresence />
  </section>
</div>
