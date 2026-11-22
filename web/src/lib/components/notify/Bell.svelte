<script lang="ts">
  import { onMount } from 'svelte';
  import { mdiBell } from '@mdi/js';
  import { t } from '$lib/i18n';
  import { loadNotifications, notifications, onNotificationMessage, resetNotifications } from '$lib/notify';
  import { isOpenCenterMessage, wantsCenter } from '$lib/push';
  import { onAccessChanged, onNotification, onReconnected } from '$lib/ws';
  import Icon from '../Icon.svelte';
  import Center from './Center.svelte';

  /**
   * The bell of the shell: the unread count as badge (a number, not only a
   * colour) and the notification center in a panel. Live messages arrive
   * over the WebSocket; after a reconnect or a change of rights the
   * center is reloaded.
   */
  let open = $state(false);
  let root = $state<HTMLElement>();
  let button = $state<HTMLButtonElement>();

  onMount(() => {
    void loadNotifications();
    // A click on a push message: a new window arrives with ?notifications=1,
    // an open one gets a message from the service worker.
    if (wantsCenter(location.search)) {
      open = true;
      const u = new URL(location.href);
      u.searchParams.delete('notifications');
      history.replaceState(history.state, '', u.pathname + u.search + u.hash);
    }
    const onWorkerMessage = (e: MessageEvent) => {
      if (isOpenCenterMessage(e.data)) open = true;
    };
    navigator.serviceWorker?.addEventListener('message', onWorkerMessage);
    const offs = [onNotification(onNotificationMessage), onReconnected(() => void loadNotifications()), onAccessChanged(() => void loadNotifications())];
    return () => {
      navigator.serviceWorker?.removeEventListener('message', onWorkerMessage);
      offs.forEach((off) => off());
      resetNotifications();
    };
  });

  function close() {
    open = false;
    button?.focus();
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && open) {
      e.preventDefault();
      close();
    }
  }

  function onpointerdown(e: PointerEvent) {
    if (open && root && !root.contains(e.target as Node)) open = false;
  }

  const unread = $derived($notifications.unread);
</script>

<svelte:window {onkeydown} {onpointerdown} />

<div class="bell" bind:this={root}>
  <button
    type="button"
    class="secondary toggle"
    bind:this={button}
    aria-expanded={open}
    aria-controls="notify-panel"
    aria-label={unread > 0 ? t('notify.bell_unread', { count: unread }) : t('notify.bell')}
    onclick={() => (open = !open)}
  >
    <Icon path={mdiBell} size="1.25rem" />
    {#if unread > 0}<span class="badge" aria-hidden="true">{unread > 99 ? '99+' : unread}</span>{/if}
  </button>
  {#if open}
    <div class="panel" id="notify-panel" role="dialog" aria-label={t('notify.title')}>
      <Center onclose={close} />
    </div>
  {/if}
</div>

<style>
  .bell {
    position: fixed;
    top: calc(var(--space-2) + env(safe-area-inset-top, 0px));
    inset-inline-end: var(--space-2);
    z-index: 40;
  }
  .toggle {
    position: relative;
    display: inline-flex;
    align-items: center;
    padding: var(--space-2);
    box-shadow: var(--shadow-1);
  }
  .badge {
    position: absolute;
    top: -0.4rem;
    inset-inline-end: -0.4rem;
    min-width: 1.15rem;
    padding: 0 0.25rem;
    border-radius: 999px;
    background: var(--color-problem);
    color: var(--color-surface);
    font-size: var(--font-size-s);
    font-weight: 700;
    line-height: 1.15rem;
    text-align: center;
    font-variant-numeric: tabular-nums;
  }
  .panel {
    position: absolute;
    top: calc(100% + var(--space-2));
    inset-inline-end: 0;
    width: min(26rem, calc(100vw - 2 * var(--space-2)));
    max-height: min(70vh, 40rem);
    overflow-y: auto;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-l);
    box-shadow: var(--shadow-2);
    padding: var(--space-3);
  }
</style>
