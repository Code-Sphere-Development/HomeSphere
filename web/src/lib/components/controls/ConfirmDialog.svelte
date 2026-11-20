<script lang="ts">
  import Dialog from '../Dialog.svelte';
  import { t } from '$lib/i18n';

  /** Confirmation step for commands on security relevant capabilities and destructive admin actions. */
  let {
    message,
    onconfirm,
    oncancel,
    confirmLabel,
    danger = false
  }: { message: string; onconfirm: () => void; oncancel: () => void; confirmLabel?: string; danger?: boolean } = $props();
</script>

<Dialog title={t('controls.confirm_title')} {oncancel}>
  <p>{message}</p>
  <div class="actions">
    <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
    <button type="button" class:danger onclick={onconfirm}>{confirmLabel ?? t('controls.confirm_run')}</button>
  </div>
</Dialog>
