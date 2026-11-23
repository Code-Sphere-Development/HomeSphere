<script lang="ts">
  import AuthCard from '$lib/components/AuthCard.svelte';
  import { request } from '$lib/api';
  import { credentialsErrorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { refresh } from '$lib/stores/session';

  let username = $state('');
  let password = $state('');
  let error = $state('');
  let busy = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await request('POST', '/auth/login', { username, password });
      password = '';
      await refresh();
    } catch (err) {
      error = credentialsErrorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

<AuthCard title={t('login.title')} intro={t('login.intro')}>
  <form onsubmit={submit}>
    <label class="field">
      <span>{t('common.username')}</span>
      <input bind:value={username} autocomplete="username" autocapitalize="none" required />
    </label>
    <label class="field">
      <span>{t('common.password')}</span>
      <input type="password" bind:value={password} autocomplete="current-password" required />
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button type="submit" disabled={busy}>{t('login.submit')}</button>
  </form>
</AuthCard>
