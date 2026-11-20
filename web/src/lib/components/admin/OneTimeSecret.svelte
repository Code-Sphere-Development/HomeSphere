<script lang="ts">
  import { t } from '$lib/i18n';
  import Dialog from '../Dialog.svelte';

  /**
   * Shows a secret exactly once (new token, invitation link, recovery key).
   * It lives in the page's memory only: never in localStorage/sessionStorage,
   * gone when the dialog is closed or the page is left.
   */
  let { title, secret, hint, onclose }: { title: string; secret: string; hint: string; onclose: () => void } = $props();

  let copied = $state<'' | 'ok' | 'failed'>('');

  async function copy() {
    try {
      await navigator.clipboard.writeText(secret);
      copied = 'ok';
    } catch {
      copied = 'failed'; // the text is selectable below
    }
  }
</script>

<Dialog {title} oncancel={onclose}>
  <p>{hint}</p>
  <textarea readonly rows="3" aria-label={title} value={secret} onfocus={(e) => e.currentTarget.select()}></textarea>
  <p class="meta" role="status">
    {#if copied === 'ok'}{t('admin.secret.copied')}{:else if copied === 'failed'}{t('admin.secret.copy_failed')}{/if}
  </p>
  <div class="actions">
    <button type="button" class="secondary" onclick={copy}>{t('admin.secret.copy')}</button>
    <button type="button" onclick={onclose}>{t('admin.secret.done')}</button>
  </div>
</Dialog>

<style>
  textarea {
    width: 100%;
    box-sizing: border-box;
    font-family: ui-monospace, monospace;
    font-size: 0.85rem;
    word-break: break-all;
  }
</style>
