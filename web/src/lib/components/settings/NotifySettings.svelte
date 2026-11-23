<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';

  /** Quiet hours: info and warning go to the notification center only. */
  let from = $state('');
  let to = $state('');
  let busy = $state(false);
  let error = $state('');
  let saved = $state(false);

  onMount(async () => {
    try {
      const p = await request<{ quiet_from: string; quiet_to: string }>('GET', '/me/notify-prefs');
      from = p.quiet_from;
      to = p.quiet_to;
    } catch (e) {
      error = errorMessage(e);
    }
  });

  async function put(f: string, tt: string) {
    error = '';
    saved = false;
    busy = true;
    try {
      const p = await request<{ quiet_from: string; quiet_to: string }>('PUT', '/me/notify-prefs', { quiet_from: f, quiet_to: tt });
      from = p.quiet_from;
      to = p.quiet_to;
      saved = true;
    } catch (e) {
      error = errorMessage(e);
    } finally {
      busy = false;
    }
  }

  function save(e: SubmitEvent) {
    e.preventDefault();
    if (!from !== !to) {
      error = t('settings.quiet_incomplete');
      saved = false;
      return;
    }
    void put(from, to);
  }

  function clear() {
    void put('', '');
  }
</script>

<form onsubmit={save}>
  <p class="meta">{t('settings.notify_intro')}</p>
  <div class="field-grid">
    <label class="field">
      <span>{t('settings.quiet_from')}</span>
      <input type="time" bind:value={from} />
    </label>
    <label class="field">
      <span>{t('settings.quiet_to')}</span>
      <input type="time" bind:value={to} />
    </label>
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if saved}<p class="meta" role="status">{t('settings.quiet_saved')}</p>{/if}
  <div class="actions">
    <button type="button" class="secondary" disabled={busy || (!from && !to)} onclick={clear}>{t('settings.quiet_clear')}</button>
    <button type="submit" disabled={busy}>{t('settings.quiet_save')}</button>
  </div>
</form>
