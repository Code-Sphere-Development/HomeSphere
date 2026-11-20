<script lang="ts">
  import AuthCard from '$lib/components/AuthCard.svelte';
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { logout, refresh } from '$lib/stores/session';

  let useRecovery = $state(false);
  let code = $state('');
  let error = $state('');
  let busy = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const value = code.trim();
      await request('POST', '/auth/mfa', useRecovery ? { recovery_code: value } : { code: value });
      code = '';
      await refresh();
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }

  function toggle() {
    useRecovery = !useRecovery;
    code = '';
    error = '';
  }
</script>

<AuthCard title={t('mfa.title')} intro={t('mfa.intro')}>
  <form onsubmit={submit}>
    <label class="field">
      <span>{useRecovery ? t('mfa.recovery_code') : t('mfa.code')}</span>
      <input
        bind:value={code}
        inputmode={useRecovery ? 'text' : 'numeric'}
        autocomplete="one-time-code"
        autocapitalize="none"
        required
      />
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button type="submit" disabled={busy}>{t('mfa.submit')}</button>
    <button type="button" class="link" onclick={toggle}>
      {useRecovery ? t('mfa.use_code') : t('mfa.use_recovery')}
    </button>
    <!-- A pending session cannot call /auth/login: signing out is the way back. -->
    <button type="button" class="link" onclick={logout}>{t('common.logout')}</button>
  </form>
</AuthCard>
