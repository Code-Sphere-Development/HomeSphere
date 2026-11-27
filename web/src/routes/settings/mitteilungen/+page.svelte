<script lang="ts">
  import { t } from '$lib/i18n';
  import NotifySettings from '$lib/components/settings/NotifySettings.svelte';
  import PushSettings from '$lib/components/settings/PushSettings.svelte';
  import TelegramSettings from '$lib/components/settings/TelegramSettings.svelte';
  import SignalSettings from '$lib/components/settings/SignalSettings.svelte';
  import AlexaSettings from '$lib/components/settings/AlexaSettings.svelte';
</script>

<svelte:head><title>{t('hub.items.notify')}</title></svelte:head>

<h1 class="page-title">{t('hub.items.notify')}</h1>
<div class="settings-page">
  <section aria-labelledby="s-quiet">
    <h3 id="s-quiet">{t('settings.quiet_title')}</h3>
    <NotifySettings />
  </section>
  <PushSettings />
  <TelegramSettings />
  <SignalSettings />
  <AlexaSettings />
</div>
