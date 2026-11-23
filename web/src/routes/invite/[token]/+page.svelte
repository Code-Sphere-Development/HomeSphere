<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import AuthCard from '$lib/components/AuthCard.svelte';
  import { request } from '$lib/api';
  import { credentialsErrorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { refresh } from '$lib/stores/session';

  const token = $derived(encodeURIComponent(page.params.token ?? ''));
  let status = $state<'loading' | 'valid' | 'invalid'>('loading');
  let require2fa = $state(false);
  let username = $state('');
  let displayName = $state('');
  let password = $state('');
  let error = $state('');
  let busy = $state(false);

  onMount(async () => {
    try {
      const r = await request<{ valid: boolean; require_2fa: boolean }>('GET', `/auth/invite/${token}`);
      status = r.valid ? 'valid' : 'invalid';
      require2fa = r.require_2fa;
    } catch (err) {
      status = 'valid'; // the form shows the real error on submit
      error = credentialsErrorMessage(err);
    }
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await request('POST', `/auth/invite/${token}`, { username, display_name: displayName, password });
      password = '';
      await refresh();
    } catch (err) {
      error = credentialsErrorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

{#if status === 'invalid'}
  <AuthCard title={t('invite.title')}>
    <p class="error" role="alert">{t('invite.invalid')}</p>
    <a href="/login">{t('invite.to_login')}</a>
  </AuthCard>
{:else}
  <AuthCard title={t('invite.title')} intro={status === 'loading' ? t('common.loading') : t('invite.intro')}>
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
      </label>
      {#if require2fa}<p>{t('invite.require_2fa')}</p>{/if}
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <button type="submit" disabled={busy || status === 'loading'}>{t('invite.submit')}</button>
    </form>
  </AuthCard>
{/if}
