<script lang="ts">
  import { tick } from 'svelte';
  import { ApiError, request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { refresh } from '$lib/stores/session';

  /** Set up (or replace) two-factor authentication; new recovery codes. */
  let step = $state<'idle' | 'scan' | 'codes'>('idle');
  let currentCode = $state('');
  let needsCode = $state(false);
  let secret = $state('');
  let canvas = $state<HTMLCanvasElement>();
  let confirmCode = $state('');
  let recoveryCodes = $state<string[]>([]);
  let regenCode = $state('');
  let busy = $state(false);
  let error = $state('');

  async function begin(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const code = currentCode.trim();
      const r = await request<{ secret: string; otpauth_url: string }>('POST', '/me/totp/begin', code ? { code } : undefined);
      currentCode = '';
      secret = r.secret;
      step = 'scan';
      // The secret is only rendered locally; no third party sees it.
      const QRCode = (await import('qrcode')).default;
      await tick(); // the canvas is mounted now
      if (canvas) await QRCode.toCanvas(canvas, r.otpauth_url, { width: 220, margin: 1 });
    } catch (err) {
      if (err instanceof ApiError && err.code === 'totp_already_enrolled') needsCode = true;
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }

  async function confirm(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const r = await request<{ recovery_codes: string[] }>('POST', '/me/totp/confirm', { code: confirmCode.trim() });
      confirmCode = '';
      secret = '';
      recoveryCodes = r.recovery_codes;
      step = 'codes';
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }

  async function regenerate(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const r = await request<{ recovery_codes: string[] }>('POST', '/me/totp/recovery-codes', { code: regenCode.trim() });
      regenCode = '';
      recoveryCodes = r.recovery_codes;
      step = 'codes';
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }

  // The codes stay visible until the session state is refreshed.
  async function done() {
    busy = true;
    error = '';
    try {
      await refresh();
      recoveryCodes = [];
      needsCode = false;
      step = 'idle';
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

{#if step === 'codes'}
  <p>{t('enroll.recovery_intro')}</p>
  <ul class="codes">
    {#each recoveryCodes as c (c)}<li><code>{c}</code></li>{/each}
  </ul>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <div class="actions"><button onclick={done} disabled={busy}>{t('enroll.recovery_saved')}</button></div>
{:else if step === 'scan'}
  <p>{t('enroll.scan')}</p>
  <canvas bind:this={canvas} aria-label={t('enroll.qr_alt')}></canvas>
  {#if secret}<p>{t('enroll.manual')} <code>{secret}</code></p>{/if}
  <form onsubmit={confirm}>
    <label class="field">
      <span>{t('enroll.code')}</span>
      <input bind:value={confirmCode} inputmode="numeric" autocomplete="one-time-code" required />
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={() => ((step = 'idle'), (error = ''))}>{t('common.cancel')}</button>
      <button type="submit" disabled={busy}>{t('enroll.confirm')}</button>
    </div>
  </form>
{:else}
  <form onsubmit={begin}>
    <p class="meta">{t('settings.totp_intro')}</p>
    <label class="field">
      <span>{t('settings.totp_current_code')}</span>
      <input bind:value={currentCode} inputmode="numeric" autocomplete="one-time-code" required={needsCode} />
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions"><button type="submit" disabled={busy}>{t('settings.totp_setup')}</button></div>
  </form>
  <form onsubmit={regenerate}>
    <p class="meta">{t('settings.recovery_intro')}</p>
    <label class="field">
      <span>{t('settings.totp_current_code')}</span>
      <input bind:value={regenCode} inputmode="numeric" autocomplete="one-time-code" required />
    </label>
    <div class="actions"><button type="submit" class="secondary" disabled={busy}>{t('settings.recovery_new')}</button></div>
  </form>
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
  form + form {
    margin-top: 1.25rem;
    padding-top: 1.25rem;
    border-top: 1px solid var(--color-border);
  }
</style>
