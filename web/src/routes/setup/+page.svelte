<script lang="ts">
  import AuthCard from '$lib/components/AuthCard.svelte';
  import { request } from '$lib/api';
  import { credentialsErrorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { refresh } from '$lib/stores/session';

  let username = $state('');
  let displayName = $state('');
  let password = $state('');
  let error = $state('');
  let busy = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await request('POST', '/auth/setup', {
        username,
        display_name: displayName,
        password,
        locale: $locale
      });
      password = '';
      await refresh();
    } catch (err) {
      error = credentialsErrorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

<AuthCard title={t('setup.title')} intro={t('setup.intro')}>
  <form onsubmit={submit}>
    <label class="field">
      <span>{t('common.username')}</span>
      <input bind:value={username} autocomplete="username" autocapitalize="none" required />
    </label>
    <label class="field">
      <span>{t('common.display_name')}</span>
      <input bind:value={displayName} autocomplete="name" />
    </label>
    <label class="field">
      <span>{t('common.password')}</span>
      <input type="password" bind:value={password} autocomplete="new-password" required />
      <small>{t('setup.password_hint')}</small>
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button type="submit" disabled={busy}>{t('setup.submit')}</button>
  </form>
</AuthCard>
