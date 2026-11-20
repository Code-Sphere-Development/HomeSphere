<script lang="ts">
  import Dialog from '../Dialog.svelte';
  import { t } from '$lib/i18n';

  /** Asks for the user's PIN before a command (capability require_pin). */
  let {
    error = '',
    busy = false,
    onsubmit,
    oncancel
  }: { error?: string; busy?: boolean; onsubmit: (pin: string) => void; oncancel: () => void } = $props();

  let pin = $state('');

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const p = pin.trim();
    pin = '';
    if (p) onsubmit(p);
  }
</script>

<Dialog title={t('controls.pin_title')} {oncancel}>
  <form onsubmit={submit}>
    <label class="field">
      <span>{t('controls.pin')}</span>
      <input
        type="password"
        inputmode="numeric"
        autocomplete="off"
        pattern="[0-9]*"
        maxlength="8"
        bind:value={pin}
        required
      />
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
      <button type="submit" disabled={busy}>{t('common.confirm')}</button>
    </div>
  </form>
</Dialog>
