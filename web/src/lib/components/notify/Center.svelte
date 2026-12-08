<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { formatDate, t } from '$lib/i18n';
  import {
    ack,
    deleteNotification,
    deleteReadNotifications,
    isDeletable,
    levelIcons,
    loadMoreNotifications,
    loadNotifications,
    markAllRead,
    markRead,
    notifications
  } from '$lib/notify';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '../admin/ConfirmHost.svelte';
  import { isTaskNotification, taskDashboardPath } from '$lib/tasks';
  import { mdiDelete } from '@mdi/js';
  import Icon from '../Icon.svelte';

  /**
   * The notification center: the user's entries, newest first. The level
   * is shown as icon and word, unread entries are marked "New" (not only
   * by weight); a critical entry stays open until acknowledged.
   */
  let { onclose }: { onclose?: () => void } = $props();
  let busy = $state(false);
  /** Why the last read/acknowledge failed ('' while none did). */
  let actionError = $state('');
  const confirm = new Confirmer();

  onMount(() => {
    if (!$notifications.loaded) void loadNotifications();
  });

  /** A task reminder or the overdue digest leads to the Aufgaben dashboard (else the start page). */
  async function openTasks() {
    const path = await taskDashboardPath();
    onclose?.();
    await goto(path);
  }

  /** Runs a read/acknowledge; a failure is shown (an unacknowledged critical entry must not look handled). */
  async function run(fn: () => Promise<void>, failure = 'notify.action_failed') {
    busy = true;
    actionError = '';
    try {
      await fn();
    } catch {
      actionError = t(failure);
      await loadNotifications().catch(() => {});
    } finally {
      busy = false;
    }
  }
</script>

<section class="center" aria-label={t('notify.title')}>
  <header>
    <h2>{t('notify.title')}</h2>
    <div class="row">
      <button type="button" class="secondary" disabled={busy || $notifications.unread === 0} onclick={() => run(markAllRead)}>
        {t('notify.read_all')}
      </button>
      <button
        type="button"
        class="secondary"
        disabled={busy || $notifications.items.length === 0}
        onclick={() => confirm.ask(t('notify.delete_read_confirm'), () => run(deleteReadNotifications, 'notify.delete_failed'), t('notify.delete_read'))}
      >
        {t('notify.delete_read')}
      </button>
      {#if onclose}<button type="button" class="secondary" onclick={onclose}>{t('notify.close')}</button>{/if}
    </div>
  </header>
  {#if $notifications.failed}<p class="error" role="alert">{t('notify.loading_failed')}</p>{/if}
  {#if actionError}<p class="error" role="alert">{actionError}</p>{/if}
  {#if !$notifications.loaded && !$notifications.failed}
    <p class="meta" aria-live="polite">{t('common.loading')}</p>
  {:else if $notifications.loaded && $notifications.items.length === 0}
    <p class="meta">{t('notify.empty')}</p>
  {:else}
    <ul>
      {#each $notifications.items as n (n.id)}
        <li class="item {n.level}" class:unread={!n.read_at}>
          <div class="head">
            <span class="level"><Icon path={levelIcons[n.level]} size="1.1rem" /> {t(`notify.level.${n.level}`)}</span>
            {#if !n.read_at}<span class="new">{t('notify.new')}</span>{/if}
            {#if n.count > 1}<span class="count">{t('notify.count', { count: n.count })}</span>{/if}
            <time class="meta" datetime={n.last_at}>{formatDate(new Date(n.last_at))}</time>
          </div>
          <p class="title">{n.title}</p>
          {#if n.body}<p class="body">{n.body}</p>{/if}
          <div class="row">
            {#if isTaskNotification(n.key)}
              <button type="button" onclick={openTasks}>{t('notify.open_tasks')}</button>
            {/if}
            {#if n.level === 'critical' && !n.acked_at}
              <span class="needs-ack">{t('notify.needs_ack')}</span>
              <button type="button" disabled={busy} onclick={() => run(() => ack(n.id), 'notify.ack_failed')}>{t('notify.ack')}</button>
            {:else if n.level === 'critical'}
              <span class="meta">{t('notify.acked')}</span>
            {/if}
            {#if !n.read_at}
              <button type="button" class="secondary" disabled={busy} onclick={() => run(() => markRead(n.id))}>{t('notify.mark_read')}</button>
            {/if}
            <button
              type="button"
              class="secondary icon-btn"
              disabled={busy || !isDeletable(n)}
              aria-label={t('notify.delete')}
              title={isDeletable(n) ? t('notify.delete') : t('notify.delete_blocked')}
              onclick={() => run(() => deleteNotification(n.id), 'notify.delete_failed')}
            >
              <Icon path={mdiDelete} size="1.1rem" />
            </button>
          </div>
        </li>
      {/each}
    </ul>
    {#if $notifications.next}
      <div class="actions">
        <button type="button" class="secondary" disabled={busy} onclick={() => run(loadMoreNotifications)}>{t('notify.load_more')}</button>
      </div>
    {/if}
  {/if}
</section>
<ConfirmHost c={confirm} />

<style>
  .center {
    display: grid;
    gap: var(--space-3);
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  h2 {
    margin: 0;
    font-size: var(--font-size-l);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  .item {
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    padding: var(--space-3);
    display: grid;
    gap: var(--space-2);
  }
  .item.unread {
    border-inline-start: 4px solid var(--color-accent);
  }
  .item.critical.unread {
    border-inline-start-color: var(--color-problem);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    font-size: var(--font-size-s);
  }
  .level {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    font-weight: 600;
  }
  .critical .level,
  .needs-ack {
    color: var(--color-problem);
  }
  .warning .level {
    color: var(--color-warn);
  }
  .new {
    background: var(--color-accent);
    color: var(--color-accent-text);
    border-radius: var(--radius-s);
    padding: 0 var(--space-2);
    font-weight: 600;
  }
  .count {
    font-variant-numeric: tabular-nums;
    font-weight: 600;
  }
  .head time {
    margin-inline-start: auto;
  }
  .title {
    margin: 0;
    font-weight: 600;
  }
  .unread .title {
    font-weight: 700;
  }
  .body {
    margin: 0;
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  .icon-btn {
    margin-inline-start: auto;
    display: inline-flex;
    align-items: center;
  }
  .needs-ack {
    font-weight: 600;
    font-size: var(--font-size-s);
  }
</style>
