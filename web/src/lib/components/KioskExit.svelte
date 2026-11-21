<script lang="ts">
  import { onDestroy } from 'svelte';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { EXIT_PRESS_MS, exitKiosk } from '$lib/kiosk';
  import { currentClientId, reloadMe } from '$lib/stores/app';
  import Dialog from './Dialog.svelte';

  /** The way out of kiosk mode: an invisible 48x48 area top left, 2 s long press, then a confirmation. */
  let asking = $state(false);
  let busy = $state(false);
  let error = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;

  function start() {
    clearTimeout(timer);
    timer = setTimeout(() => (asking = true), EXIT_PRESS_MS);
  }
  const cancel = () => clearTimeout(timer);
  // Leaving kiosk mode (or the page) while pressed: no dialog afterwards.
  onDestroy(cancel);

  async function leave() {
    busy = true;
    error = '';
    try {
      await exitKiosk(currentClientId());
      await reloadMe(); // the shell shows the navigation again
      asking = false;
    } catch (e) {
      error = errorMessage(e);
    } finally {
      busy = false;
    }
  }
</script>

<div
  class="corner"
  data-testid="kiosk-exit"
  role="presentation"
  onpointerdown={start}
  onpointerup={cancel}
  onpointerleave={cancel}
  onpointercancel={cancel}
  oncontextmenu={(e) => e.preventDefault()}
></div>

{#if asking}
  <Dialog title={t('kiosk.exit_title')} oncancel={() => (asking = false)}>
    <p>{t('kiosk.exit_text')}</p>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={() => (asking = false)}>{t('common.cancel')}</button>
      <button type="button" disabled={busy} onclick={leave}>{t('kiosk.exit')}</button>
    </div>
  </Dialog>
{/if}

<style>
  .corner {
    position: fixed;
    top: 0;
    left: 0;
    width: 48px;
    height: 48px;
    z-index: 45;
    touch-action: none;
    user-select: none;
    -webkit-touch-callout: none;
  }
</style>
