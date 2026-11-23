<script lang="ts">
  import { request } from '$lib/api';
  import { credentialsErrorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';

  let current = $state('');
  let next = $state('');
  let repeat = $state('');
  let busy = $state(false);
  let error = $state('');
  let saved = $state(false);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    saved = false;
    if (next !== repeat) {
      error = t('settings.password_mismatch');
      return;
    }
    busy = true;
    try {
      await request('POST', '/me/password', { current, new: next });
      current = next = repeat = '';
      saved = true;
    } catch (err) {
      error = credentialsErrorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

<form onsubmit={save}>
  <label class="field">
    <span>{t('settings.current_password')}</span>
    <input type="password" bind:value={current} required autocomplete="current-password" />
  </label>
  <label class="field">
    <span>{t('settings.new_password')}</span>
    <input type="password" bind:value={next} required autocomplete="new-password" />
  </label>
  <label class="field">
    <span>{t('settings.repeat_password')}</span>
    <input type="password" bind:value={repeat} required autocomplete="new-password" />
  </label>
  <p class="meta">{t('settings.password_hint')}</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if saved}<p class="meta" role="status">{t('settings.password_saved')}</p>{/if}
  <div class="actions"><button type="submit" disabled={busy}>{t('settings.change_password')}</button></div>
</form>
