<script lang="ts">
  import { t } from '$lib/i18n';
  import { logout, session } from '$lib/stores/session';
</script>

<main>
  <h1>{t('home.welcome', { name: $session.state?.user?.display_name ?? '' })}</h1>
  <button class="link" onclick={logout}>{t('common.logout')}</button>
</main>
