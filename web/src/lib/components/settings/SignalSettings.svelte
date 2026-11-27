<script lang="ts">
  import { onMount } from 'svelte';
  import { Act } from '$lib/admin/act.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import { formatDate, t } from '$lib/i18n';
  import {
    clearSignalAdmin,
    confirmSignalLink,
    getSignal,
    getSignalAdmin,
    setSignalAdmin,
    startSignalLink,
    unlinkSignal,
    type SignalConfig,
    type SignalState
  } from '$lib/signal';
  import { session } from '$lib/stores/session';

  /**
   * Signal of the signed-in user: link a number (a code goes to it through
   * Signal), unlink; administrators also set the signal-cli-rest-api service
   * in a dialog.
   */
  let me = $state<SignalState | null>(null);
  let admin = $state<SignalConfig | null>(null);
  let number = $state('');
  let code = $state('');
  let waiting = $state(false);
  let adminForm = $state<null | SignalConfig>(null);
  const act = new Act();
  const isAdmin = $derived(!!$session.state?.user?.is_admin);

  async function load() {
    await act.run(async () => {
      me = await getSignal();
      if (isAdmin) admin = await getSignalAdmin();
    });
  }
  onMount(load);

  async function start(e: Event) {
    e.preventDefault();
    if (await act.run(() => startSignalLink(number.trim()))) waiting = true;
  }
  async function confirm(e: Event) {
    e.preventDefault();
    if (await act.run(() => confirmSignalLink(code.trim()))) {
      waiting = false;
      code = number = '';
      await load();
    }
  }
  async function unlink() {
    if (await act.run(unlinkSignal)) await load();
  }
  async function saveAdmin(e: Event) {
    e.preventDefault();
    const f = adminForm;
    if (f && (await act.run(async () => (admin = await setSignalAdmin({ api_url: f.api_url.trim(), sender: f.sender.trim() }))))) {
      adminForm = null;
      await load();
    }
  }
  async function clearAdmin() {
    if (await act.run(clearSignalAdmin)) {
      admin = null;
      adminForm = null;
      await load();
    }
  }
</script>

<section class="signal" aria-labelledby="signal-h">
  <h3 id="signal-h">Signal</h3>
  <p class="meta">{t('settings.signal.intro')}</p>
  {#if me}
    {#if !me.configured}
      <p class="meta" role="note">{isAdmin ? t('settings.signal.not_configured_admin') : t('settings.signal.not_configured')}</p>
    {:else if me.link}
      <p>
        <strong>{t('settings.signal.linked', { number: me.link.number })}</strong>
        <span class="meta">{t('settings.telegram_since', { when: formatDate(new Date(me.link.linked_at), { dateStyle: 'medium', timeStyle: 'short' }) })}</span>
      </p>
      <div class="actions"><button type="button" class="secondary" disabled={act.busy} onclick={unlink}>{t('settings.signal.unlink')}</button></div>
    {:else if waiting}
      <form onsubmit={confirm}>
        <label class="field">
          <span>{t('settings.signal.code')}</span>
          <input bind:value={code} inputmode="numeric" autocomplete="one-time-code" maxlength="6" required />
        </label>
        <p class="meta">{t('settings.signal.code_hint', { number })}</p>
        <div class="actions">
          <button type="button" class="secondary" onclick={() => (waiting = false)}>{t('common.cancel')}</button>
          <button type="submit" disabled={act.busy}>{t('settings.signal.confirm')}</button>
        </div>
      </form>
    {:else}
      <form onsubmit={start}>
        <label class="field">
          <span>{t('settings.signal.number')}</span>
          <input bind:value={number} type="tel" placeholder="+49 170 1234567" autocomplete="tel" required />
        </label>
        <div class="actions"><button type="submit" disabled={act.busy || !number.trim()}>{t('settings.signal.send_code')}</button></div>
      </form>
    {/if}
  {/if}
  {#if isAdmin}
    <div class="actions">
      <button type="button" class="secondary" onclick={() => (adminForm = { api_url: admin?.api_url ?? '', sender: admin?.sender ?? '' })}
        >{admin ? t('settings.signal.admin_edit') : t('settings.signal.admin_setup')}</button
      >
    </div>
  {/if}
  {#if act.error && !adminForm}<p class="error" role="alert">{act.error}</p>{/if}
</section>

{#if adminForm}
  <Dialog title={t('settings.signal.admin_title')} oncancel={() => (adminForm = null)}>
    <form class="admin-form" onsubmit={saveAdmin}>
      <p class="meta">{t('settings.signal.admin_hint')}</p>
      <label class="field"><span>{t('settings.signal.api_url')}</span><input type="url" bind:value={adminForm.api_url} required placeholder="http://signal-api:8080" autocomplete="off" /></label>
      <label class="field"><span>{t('settings.signal.sender')}</span><input type="tel" bind:value={adminForm.sender} required placeholder="+49 170 0000000" autocomplete="off" /></label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        {#if admin}<button type="button" class="danger" disabled={act.busy} onclick={clearAdmin}>{t('admin.delete')}</button>{/if}
        <button type="button" class="secondary" onclick={() => (adminForm = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<style>
  .admin-form {
    display: grid;
    gap: var(--space-3);
  }
</style>
