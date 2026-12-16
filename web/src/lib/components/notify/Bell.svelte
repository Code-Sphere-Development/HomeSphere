<script lang="ts">
  import { onMount, tick } from 'svelte';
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
  let panel = $state<HTMLElement>();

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

  async function toggle() {
    open = !open;
    if (open) {
      await tick();
      panel?.focus();
    }
  }

  function close() {
    open = false;
    button?.focus();
  }

  /** Esc belongs to a menu or confirmation that is open on top of the panel. */
  const covered = () => !!document.querySelector('[role="menu"], [aria-modal="true"]');

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && open && !covered()) {
      e.preventDefault();
      close();
    }
  }

  function onpointerdown(e: PointerEvent) {
    const n = e.target as Element;
    // The "⋯" menu lives in <body>, a confirmation dialog on top of the panel: both count as inside.
    if (open && root && !root.contains(n) && !n.closest?.('[role="menu"], [aria-modal="true"]')) open = false;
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
    onclick={toggle}
  >
    <Icon path={mdiBell} size="1.25rem" />
    {#if unread > 0}<span class="badge" aria-hidden="true">{unread > 99 ? '99+' : unread}</span>{/if}
  </button>
  {#if open}
    <div class="scrim" aria-hidden="true"></div>
    <div class="panel" id="notify-panel" role="dialog" aria-label={t('notify.title')} tabindex="-1" bind:this={panel}>
      <Center onclose={close} />
    </div>
  {/if}
</div>

<style>
  /* Placed by the shell (top right of the content, in line with the page head). */
  .bell {
    position: relative;
  }
  .toggle {
    position: relative;
    display: inline-grid;
    place-items: center;
    width: var(--control-height);
    height: var(--control-height);
    padding: 0;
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
    z-index: 40;
    width: min(26rem, calc(100vw - 2 * var(--space-2)));
    max-height: min(70vh, 40rem);
    display: flex;
    flex-direction: column;
    overflow: hidden;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-l);
    box-shadow: var(--shadow-2);
  }
  .panel:focus {
    outline: none;
  }
  .scrim {
    display: none;
  }
  /* Phone: a sheet from the bottom over the full width. */
  @media (max-width: 600px) {
    .scrim {
      display: block;
      position: fixed;
      inset: 0;
      z-index: 39;
      background: rgb(0 0 0 / 0.4);
    }
    .panel {
      position: fixed;
      inset-inline: 0;
      top: auto;
      bottom: 0;
      z-index: 40;
      width: auto;
      max-height: 90dvh;
      border-inline: 0;
      border-bottom: 0;
      border-radius: var(--radius-l) var(--radius-l) 0 0;
      animation: sheet-up 0.2s ease-out;
    }
  }
  @keyframes sheet-up {
    from {
      transform: translateY(2rem);
      opacity: 0;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .panel {
      animation: none;
    }
  }
</style>
