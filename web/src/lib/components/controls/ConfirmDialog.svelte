<script lang="ts">
  import Dialog from '../Dialog.svelte';
  import { t } from '$lib/i18n';

  /** Confirmation step for commands on security relevant capabilities. */
  let {
    message,
    onconfirm,
    oncancel
  }: { message: string; onconfirm: () => void; oncancel: () => void } = $props();
</script>

<Dialog title={t('controls.confirm_title')} {oncancel}>
  <p>{message}</p>
  <div class="actions">
    <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
    <button type="button" onclick={onconfirm}>{t('controls.confirm_run')}</button>
  </div>
</Dialog>
