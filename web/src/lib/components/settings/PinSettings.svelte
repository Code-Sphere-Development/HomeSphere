<script lang="ts">
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';

  let password = $state('');
  let pin = $state('');
  let busy = $state(false);
  let error = $state('');
  let saved = $state(false);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    saved = false;
    if (!/^[0-9]{4,8}$/.test(pin)) {
      error = t('settings.pin_format');
      return;
    }
    busy = true;
    try {
      await request('POST', '/me/pin', { password, pin });
      password = pin = '';
      saved = true;
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }
</script>

<form onsubmit={save}>
  <p class="meta">{t('settings.pin_intro')}</p>
  <label class="field">
    <span>{t('settings.current_password')}</span>
    <input type="password" bind:value={password} required autocomplete="current-password" />
  </label>
  <label class="field">
    <span>{t('settings.new_pin')}</span>
    <input type="password" inputmode="numeric" maxlength="8" bind:value={pin} required autocomplete="off" />
  </label>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if saved}<p class="meta" role="status">{t('settings.pin_saved')}</p>{/if}
  <div class="actions"><button type="submit" disabled={busy}>{t('settings.set_pin')}</button></div>
</form>
