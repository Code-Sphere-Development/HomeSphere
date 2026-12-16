<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { t } from '$lib/i18n';
  import {
    ack,
    deleteNotification,
    deleteReadNotifications,
    entryTime,
    groupByDay,
    isDeletable,
    levelIcons,
    loadMoreNotifications,
    loadNotifications,
    markAllRead,
    markRead,
    notifications,
    notificationTarget,
    sortEntries,
    targetPath,
    type NotificationEntry,
    type Target
  } from '$lib/notify';
  import { app } from '$lib/stores/app';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '../admin/ConfirmHost.svelte';
  import ActionMenu, { type MenuItem } from '../admin/ActionMenu.svelte';
  import { mdiChevronRight, mdiClose } from '@mdi/js';
  import Icon from '../Icon.svelte';

  /**
   * The notification center: the user's entries, newest first, in a window
   * with a fixed head (title, menu, filter) and a scrolling list. Unacknowledged
   * critical entries are pinned on top whatever the filter says. A row is one
   * button: it marks the entry read and opens what it is about (or, without a
   * target, shows its full text). The level is icon plus word, never colour alone.
   */
  let { onclose }: { onclose?: () => void } = $props();
  let busy = $state(false);
  /** Why the last read/acknowledge failed ('' while none did). */
  let actionError = $state('');
  let filter = $state<'unread' | 'all'>('unread');
  /** Entries marked read in this session stay in the unread view until the filter changes. */
  let seen = $state<Record<string, true>>({});
  let expanded = $state<Record<string, true>>({});
  const confirm = new Confirmer();
  const uid = $props.id();

  onMount(() => {
    if (!$notifications.loaded) void loadNotifications();
  });

  const isAdmin = $derived(!!$app.me?.is_admin);
  const now = () => new Date();
  const pinned = $derived(sortEntries($notifications.items.filter((n) => n.level === 'critical' && !n.acked_at)));
  const rest = $derived(
    $notifications.items.filter((n) => !(n.level === 'critical' && !n.acked_at) && (filter === 'all' || !n.read_at || seen[n.id]))
  );
  const groups = $derived(groupByDay(rest, now()));
  const hasRead = $derived($notifications.items.some((n) => n.read_at) || !!$notifications.next);

  const menu = $derived<MenuItem[]>([
    { label: t('notify.read_all'), disabled: busy || $notifications.unread === 0, onclick: () => void run(markAllRead) },
    {
      label: t('notify.delete_read'),
      disabled: busy || !hasRead,
      onclick: () => confirm.ask(t('notify.delete_read_confirm'), () => run(deleteReadNotifications, 'notify.delete_failed'), t('notify.delete_read'))
    },
    {
      label: t('notify.settings'),
      onclick: () => {
        onclose?.();
        void goto('/settings/mitteilungen');
      }
    }
  ]);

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

  function setFilter(f: 'unread' | 'all') {
    filter = f;
    seen = {};
  }

  /** Opens what the entry is about and closes the window; false if there is no (resolvable) target. */
  async function open(n: NotificationEntry, target: Target | null): Promise<boolean> {
    if (!target) return false;
    const path = await targetPath(n, target);
    if (!path) return false;
    onclose?.();
    await goto(path);
    return true;
  }

  /** Tap on a row: read, then open the target or show the full text. */
  async function tap(n: NotificationEntry) {
    if (!n.read_at) {
      seen[n.id] = true;
      await run(() => markRead(n.id));
    }
    if (await open(n, notificationTarget(n, isAdmin))) return;
    if (expanded[n.id]) delete expanded[n.id];
    else expanded[n.id] = true;
  }

  const targetLabel = (target: Target) => t(target === 'tasks' ? 'notify.open_tasks' : target === 'device' ? 'notify.open_device' : 'notify.open_health');

  /** Arrow keys move between the two tabs. */
  function tabKey(e: KeyboardEvent) {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' && e.key !== 'Home' && e.key !== 'End') return;
    e.preventDefault();
    const next = e.key === 'ArrowRight' || e.key === 'End' ? 'all' : 'unread';
    setFilter(next);
    document.getElementById(`${uid}-tab-${next}`)?.focus();
  }
</script>

{#snippet levelBadge(n: NotificationEntry)}
  <span class="lv {n.level}"><Icon path={levelIcons[n.level]} size="1.1rem" /><span class="sr">{t(`notify.level.${n.level}`)}</span></span>
{/snippet}

<section class="center" aria-label={t('notify.title')}>
  <header>
    <h2>{t('notify.title')}</h2>
    <ActionMenu items={menu} label={t('notify.menu')} />
    {#if onclose}
      <button type="button" class="secondary icon-btn" aria-label={t('notify.close')} title={t('notify.close')} onclick={onclose}>
        <Icon path={mdiClose} size="1.25rem" />
      </button>
    {/if}
  </header>
  <div class="tabs" role="tablist" aria-label={t('notify.filter')} tabindex="-1">
    <button
      type="button"
      role="tab"
      id="{uid}-tab-unread"
      class="tab"
      aria-selected={filter === 'unread'}
      aria-controls="{uid}-panel"
      tabindex={filter === 'unread' ? 0 : -1}
      onclick={() => setFilter('unread')}
      onkeydown={tabKey}
    >
      {t('notify.tab_unread')}{#if $notifications.unread > 0}<span class="cnt">{$notifications.unread}</span>{/if}
    </button>
    <button
      type="button"
      role="tab"
      id="{uid}-tab-all"
      class="tab"
      aria-selected={filter === 'all'}
      aria-controls="{uid}-panel"
      tabindex={filter === 'all' ? 0 : -1}
      onclick={() => setFilter('all')}
      onkeydown={tabKey}
    >
      {t('notify.tab_all')}
    </button>
  </div>
  {#if $notifications.failed}<p class="error msg" role="alert">{t('notify.loading_failed')}</p>{/if}
  {#if actionError}<p class="error msg" role="alert">{actionError}</p>{/if}

  <div class="scroll" id="{uid}-panel" role="tabpanel" aria-labelledby="{uid}-tab-{filter}">
    {#if !$notifications.loaded && !$notifications.failed}
      <p class="meta pad" aria-live="polite">{t('common.loading')}</p>
    {:else}
      {#if pinned.length > 0}
        <ul class="pinned" aria-label={t('notify.pinned_title')}>
          {#each pinned as n (n.id)}
            {@const target = notificationTarget(n, isAdmin)}
            <li class="crit">
              <div class="crit-head">
                {@render levelBadge(n)}
                <div class="g">
                  <p class="title" title={n.body ? `${n.title}\n${n.body}` : n.title}>
                    {n.title}{#if n.count > 1}<span class="badge">{t('notify.count', { count: n.count })}</span>{/if}
                  </p>
                  {#if n.body}<p class="body">{n.body}</p>{/if}
                  <p class="meta"><time datetime={n.last_at}>{entryTime(n, now())}</time></p>
                </div>
                <button
                  type="button"
                  class="secondary icon-btn"
                  disabled
                  aria-label={t('notify.delete')}
                  title={isDeletable(n) ? t('notify.delete') : t('notify.delete_blocked')}
                >
                  <Icon path={mdiClose} size="1.1rem" />
                </button>
              </div>
              <div class="crit-actions">
                <button type="button" disabled={busy} onclick={() => run(() => ack(n.id), 'notify.ack_failed')}>{t('notify.ack')}</button>
                {#if target}
                  <button type="button" class="secondary" onclick={() => open(n, target)}>{targetLabel(target)}</button>
                {/if}
                <span class="needs-ack">{t('notify.pinned')}</span>
              </div>
            </li>
          {/each}
        </ul>
      {/if}

      {#if groups.length === 0 && pinned.length === 0 && !$notifications.next}
        {#if filter === 'unread'}
          <div class="empty">
            <p class="empty-title">{t('notify.all_done')}</p>
            <p class="meta">{t('notify.none_unread')}</p>
            <button type="button" class="link" onclick={() => setFilter('all')}>{t('notify.show_all')}</button>
          </div>
        {:else}
          <p class="meta pad center-text">{t('notify.empty')}</p>
        {/if}
      {/if}

      {#each groups as g (g.key)}
        <div class="day" role="group" aria-labelledby="{uid}-d-{g.key}">
          <h3 class="sec" id="{uid}-d-{g.key}">{g.label}</h3>
          <ul>
            {#each g.items as n (n.id)}
              {@const target = notificationTarget(n, isAdmin)}
              <li class="n" class:unread={!n.read_at}>
                <button type="button" class="row" aria-expanded={target ? undefined : !!expanded[n.id]} title={n.body ? `${n.title}\n${n.body}` : n.title} onclick={() => tap(n)}>
                  {@render levelBadge(n)}
                  <span class="g">
                    <span class="t">
                      {#if !n.read_at}<span class="sr">{t('notify.unread_state')}: </span>{/if}{n.title}{#if n.count > 1}<span class="badge">{t('notify.count', { count: n.count })}</span>{/if}
                    </span>
                    {#if n.body}<span class="b2" class:full={expanded[n.id]}>{n.body}</span>{/if}
                  </span>
                  <time class="time" datetime={n.last_at}>{entryTime(n, now())}</time>
                  {#if !n.read_at}<span class="dot" aria-hidden="true"></span>{/if}
                  {#if target}<span class="go" aria-hidden="true"><Icon path={mdiChevronRight} size="1.1rem" /></span>{/if}
                </button>
                <button
                  type="button"
                  class="del"
                  disabled={busy || !isDeletable(n)}
                  aria-label={t('notify.delete')}
                  title={isDeletable(n) ? t('notify.delete') : t('notify.delete_blocked')}
                  onclick={() => run(() => deleteNotification(n.id), 'notify.delete_failed')}
                >
                  <Icon path={mdiClose} size="1rem" />
                </button>
              </li>
            {/each}
          </ul>
        </div>
      {/each}

      {#if $notifications.next}
        <div class="more">
          <button type="button" class="secondary" disabled={busy} onclick={() => run(loadMoreNotifications)}>{t('notify.load_older')}</button>
        </div>
      {/if}
    {/if}
  </div>
</section>
<ConfirmHost c={confirm} />

<style>
  .center {
    display: flex;
    flex-direction: column;
    min-height: 0;
    flex: 1 1 auto;
    max-height: inherit;
  }
  header {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    padding: var(--space-3) var(--space-3) var(--space-2) var(--space-4);
    flex: none;
  }
  h2 {
    flex: 1;
    margin: 0;
    font-size: var(--font-size-l);
  }
  .icon-btn {
    display: inline-grid;
    place-items: center;
    min-width: var(--control-height);
    min-height: var(--control-height);
    padding: 0;
    border-color: transparent;
    background: transparent;
  }
  header :global(.more) {
    min-height: var(--control-height);
    border-color: transparent;
    background: transparent;
  }
  .tabs {
    display: flex;
    gap: var(--space-1);
    padding: 0 var(--space-3) var(--space-2);
    flex: none;
  }
  .tab {
    min-height: 2.25rem;
    padding: 0 var(--space-3);
    border: 0;
    border-radius: 999px;
    background: transparent;
    color: var(--color-text-muted);
    font-weight: 600;
  }
  .tab[aria-selected='true'] {
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  .cnt {
    margin-inline-start: var(--space-1);
    font-variant-numeric: tabular-nums;
  }
  .msg {
    margin: 0 var(--space-3) var(--space-2);
    flex: none;
  }
  .scroll {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    overscroll-behavior: contain;
    padding-bottom: max(var(--space-2), env(safe-area-inset-bottom));
  }
  .pad {
    padding: var(--space-4);
    margin: 0;
  }
  .center-text {
    text-align: center;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  /* The level: icon in a coloured circle (plus the word for screen readers). */
  .lv {
    position: relative;
    flex: none;
    display: grid;
    place-items: center;
    width: 2rem;
    height: 2rem;
    border-radius: 50%;
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  .lv.warning {
    background: var(--color-on-soft);
    color: var(--color-warn);
  }
  .lv.critical {
    background: color-mix(in srgb, var(--color-problem) 16%, var(--color-surface-raised));
    color: var(--color-problem);
  }
  .g {
    flex: 1;
    min-width: 0;
    display: grid;
    gap: 2px;
    text-align: start;
  }
  .badge {
    margin-inline-start: var(--space-2);
    padding: 1px 7px;
    border-radius: 999px;
    background: var(--color-border);
    font-size: var(--font-size-s);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  .title,
  .body,
  .meta {
    margin: 0;
  }
  .title {
    font-weight: 700;
    overflow-wrap: anywhere;
  }
  .body {
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  /* Pinned critical entries. */
  .pinned {
    display: grid;
    gap: var(--space-2);
    padding: 0 var(--space-3) var(--space-2);
  }
  .crit {
    display: grid;
    gap: var(--space-2);
    padding: var(--space-3);
    border: 1px solid var(--color-problem);
    border-radius: var(--radius-m);
    background: color-mix(in srgb, var(--color-problem) 10%, var(--color-surface-raised));
  }
  .crit-head {
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
  }
  .crit-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  .crit-actions button {
    min-height: 2.75rem;
  }
  .needs-ack {
    color: var(--color-problem);
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  /* The list by days. */
  .sec {
    margin: 0;
    padding: var(--space-2) var(--space-4) var(--space-1);
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
  }
  .n {
    position: relative;
    display: flex;
    border-top: 1px solid var(--color-border-subtle);
    background: var(--color-surface-raised);
  }
  .n.unread {
    background: color-mix(in srgb, var(--color-accent-soft) 45%, var(--color-surface-raised));
  }
  .row {
    flex: 1;
    min-width: 0;
    min-height: 3.25rem;
    display: flex;
    align-items: flex-start;
    gap: var(--space-3);
    padding: var(--space-3) var(--space-4);
    border: 0;
    border-radius: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    text-align: start;
    cursor: pointer;
  }
  .row:hover {
    background: color-mix(in srgb, var(--color-text) 5%, transparent);
    filter: none;
  }
  .t {
    font-weight: 400;
    overflow-wrap: anywhere;
  }
  .unread .t {
    font-weight: 700;
  }
  .b2 {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .b2.full {
    display: block;
    overflow: visible;
  }
  .time {
    flex: none;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    white-space: nowrap;
    padding-top: 2px;
  }
  .dot {
    flex: none;
    width: 8px;
    height: 8px;
    margin-top: 8px;
    border-radius: 50%;
    background: var(--color-accent);
  }
  .go {
    flex: none;
    color: var(--color-text-muted);
    display: grid;
    padding-top: 1px;
  }
  /* Delete: a small button; pointer devices see it on hover/focus (over the time), touch always. */
  .del {
    flex: none;
    display: grid;
    place-items: center;
    width: 2.75rem;
    min-height: 2.75rem;
    align-self: flex-start;
    padding: 0;
    border: 0;
    border-radius: var(--radius-m);
    background: transparent;
    color: var(--color-text-muted);
  }
  .del:disabled {
    opacity: 0.4;
  }
  @media (hover: hover) and (pointer: fine) and (min-width: 601px) {
    .del {
      position: absolute;
      inset-inline-end: var(--space-2);
      top: var(--space-2);
      width: 2rem;
      min-height: 2rem;
      opacity: 0;
      background: var(--color-surface-raised);
      border: 1px solid var(--color-border);
    }
    .n:hover .del,
    .n:focus-within .del {
      opacity: 1;
    }
    .n:hover .time,
    .n:focus-within .time {
      visibility: hidden;
    }
  }
  .empty {
    display: grid;
    justify-items: center;
    gap: var(--space-1);
    padding: var(--space-5) var(--space-4);
    text-align: center;
  }
  .empty p {
    margin: 0;
  }
  .empty-title {
    font-weight: 700;
  }
  .link {
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    border: 0;
    background: transparent;
    color: var(--color-accent);
    font-weight: 600;
  }
  .more {
    display: grid;
    padding: var(--space-3);
    border-top: 1px solid var(--color-border-subtle);
  }
  .more button {
    min-height: 2.75rem;
  }
</style>
