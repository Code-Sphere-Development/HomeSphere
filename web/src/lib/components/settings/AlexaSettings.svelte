<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { formatDate, t } from '$lib/i18n';

  /**
   * Alexa of the signed-in user through the "Notify Me" skill: enter the
   * skill's access code (checked with a test notification), unlink.
   */
  let info = $state<{ linked: boolean; linked_at: string | null } | null>(null);
  let code = $state('');
  const act = new Act();

  async function load() {
    await act.run(async () => (info = await request<{ linked: boolean; linked_at: string | null }>('GET', '/me/alexa')));
  }
  onMount(load);

  async function link(e: Event) {
    e.preventDefault();
    if (await act.run(() => request('PUT', '/me/alexa', { access_code: code.trim() }))) {
      code = '';
      await load();
    }
  }
  async function unlink() {
    if (await act.run(() => request('DELETE', '/me/alexa'))) await load();
  }
</script>

<section aria-labelledby="alexa-h">
  <h3 id="alexa-h">Alexa</h3>
  <p class="meta">{t('settings.alexa.intro')}</p>
  {#if info?.linked}
    <p>
      <strong>{t('settings.alexa.linked')}</strong>
      {#if info.linked_at}<span class="meta">{t('settings.telegram_since', { when: formatDate(new Date(info.linked_at), { dateStyle: 'medium', timeStyle: 'short' }) })}</span>{/if}
    </p>
    <div class="actions"><button type="button" class="secondary" disabled={act.busy} onclick={unlink}>{t('settings.alexa.unlink')}</button></div>
  {:else if info}
    <form onsubmit={link}>
      <label class="field">
        <span>{t('settings.alexa.code')}</span>
        <input type="password" bind:value={code} autocomplete="off" spellcheck="false" required />
      </label>
      <p class="meta">{t('settings.alexa.code_hint')}</p>
      <div class="actions"><button type="submit" disabled={act.busy || !code.trim()}>{t('settings.alexa.link')}</button></div>
    </form>
  {/if}
  {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
</section>
