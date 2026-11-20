<script lang="ts">
  import { onMount } from 'svelte';
  import AuthCard from '$lib/components/AuthCard.svelte';
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { logout, refresh } from '$lib/stores/session';

  let secret = $state('');
  let canvas = $state<HTMLCanvasElement>();
  let code = $state('');
  let recoveryCodes = $state<string[]>([]);
  let error = $state('');
  let busy = $state(false);

  // The secret is only ever rendered locally; no third party sees it.
  onMount(async () => {
    try {
      const r = await request<{ secret: string; otpauth_url: string }>('POST', '/me/totp/begin');
      secret = r.secret;
      const QRCode = (await import('qrcode')).default;
      if (canvas) await QRCode.toCanvas(canvas, r.otpauth_url, { width: 220, margin: 1 });
    } catch (err) {
      error = errorMessage(err);
    }
  });

  async function confirm(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const r = await request<{ recovery_codes: string[] }>('POST', '/me/totp/confirm', { code: code.trim() });
      recoveryCodes = r.recovery_codes;
      code = '';
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }

  // The session leaves "enrolment required" only now, so the codes stay
  // visible until acknowledged, and until the refresh worked (on a network
  // error they would otherwise be lost).
  async function done() {
    busy = true;
    error = '';
    try {
      await refresh();
      recoveryCodes = [];
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

{#if recoveryCodes.length > 0}
  <AuthCard title={t('enroll.recovery_title')} intro={t('enroll.recovery_intro')}>
    <ul class="codes">
      {#each recoveryCodes as c (c)}<li><code>{c}</code></li>{/each}
    </ul>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button onclick={done} disabled={busy}>{t('enroll.recovery_saved')}</button>
  </AuthCard>
{:else}
  <AuthCard title={t('enroll.title')} intro={t('enroll.intro')}>
    <p>{t('enroll.scan')}</p>
    <canvas bind:this={canvas} aria-label={t('enroll.qr_alt')}></canvas>
    {#if secret}<p>{t('enroll.manual')} <code>{secret}</code></p>{/if}
    <form onsubmit={confirm}>
      <label class="field">
        <span>{t('enroll.code')}</span>
        <input bind:value={code} inputmode="numeric" autocomplete="one-time-code" required />
      </label>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <button type="submit" disabled={busy || !secret}>{t('enroll.confirm')}</button>
      <button type="button" class="link" onclick={logout}>{t('common.logout')}</button>
    </form>
  </AuthCard>
{/if}

<style>
  canvas {
    display: block;
    margin: 0 auto 1rem;
    border-radius: 0.5rem;
    background: #fff;
  }
  .codes {
    columns: 2;
    padding: 0;
    list-style: none;
  }
  code {
    word-break: break-all;
  }
</style>
