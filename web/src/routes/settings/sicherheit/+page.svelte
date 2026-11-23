<script lang="ts">
  import { t } from '$lib/i18n';
  import PasswordSettings from '$lib/components/settings/PasswordSettings.svelte';
  import PinSettings from '$lib/components/settings/PinSettings.svelte';
  import TotpSettings from '$lib/components/settings/TotpSettings.svelte';
</script>

<svelte:head><title>{t('hub.items.security')}</title></svelte:head>

<h1 class="page-title">{t('hub.items.security')}</h1>
<div class="settings-page">
  <section aria-labelledby="s-password">
    <h2 id="s-password">{t('settings.password')}</h2>
    <PasswordSettings />
  </section>
  <section aria-labelledby="s-pin">
    <h2 id="s-pin">{t('settings.pin')}</h2>
    <PinSettings />
  </section>
  <section aria-labelledby="s-totp">
    <h2 id="s-totp">{t('settings.totp')}</h2>
    <TotpSettings />
  </section>
</div>
