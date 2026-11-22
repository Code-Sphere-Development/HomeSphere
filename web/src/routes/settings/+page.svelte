<script lang="ts">
  import { t } from '$lib/i18n';
  import { logout } from '$lib/stores/session';
  import ProfileSettings from '$lib/components/settings/ProfileSettings.svelte';
  import PasswordSettings from '$lib/components/settings/PasswordSettings.svelte';
  import PinSettings from '$lib/components/settings/PinSettings.svelte';
  import TotpSettings from '$lib/components/settings/TotpSettings.svelte';
  import ClientSettings from '$lib/components/settings/ClientSettings.svelte';
  import NavigationSettings from '$lib/components/settings/NavigationSettings.svelte';
  import NotifySettings from '$lib/components/settings/NotifySettings.svelte';
  import PushSettings from '$lib/components/settings/PushSettings.svelte';
  import TelegramSettings from '$lib/components/settings/TelegramSettings.svelte';
</script>

<svelte:head><title>{t('nav.settings')}</title></svelte:head>

<h1 class="page-title">{t('nav.settings')}</h1>

<div class="sections">
  <section class="card" aria-labelledby="s-profile">
    <h2 id="s-profile">{t('settings.profile')}</h2>
    <ProfileSettings />
  </section>
  <section class="card" aria-labelledby="s-nav">
    <h2 id="s-nav">{t('settings.navigation')}</h2>
    <NavigationSettings />
  </section>
  <section class="card" aria-labelledby="s-notify">
    <h2 id="s-notify">{t('settings.notify')}</h2>
    <NotifySettings />
    <PushSettings />
    <TelegramSettings />
  </section>
  <section class="card" aria-labelledby="s-clients">
    <h2 id="s-clients">{t('settings.clients')}</h2>
    <ClientSettings />
  </section>
  <section class="card" aria-labelledby="s-password">
    <h2 id="s-password">{t('settings.password')}</h2>
    <PasswordSettings />
  </section>
  <section class="card" aria-labelledby="s-pin">
    <h2 id="s-pin">{t('settings.pin')}</h2>
    <PinSettings />
  </section>
  <section class="card" aria-labelledby="s-totp">
    <h2 id="s-totp">{t('settings.totp')}</h2>
    <TotpSettings />
  </section>
  <div class="actions"><button class="secondary" onclick={logout}>{t('common.logout')}</button></div>
</div>

<style>
  .sections {
    display: grid;
    gap: 1rem;
    max-width: 42rem;
  }
  h2 {
    font-size: 1.1rem;
    margin: 0 0 0.75rem;
  }
</style>
