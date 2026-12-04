<script lang="ts">
  import { onDestroy } from 'svelte';
  import { mdiAccount, mdiCheckCircle, mdiCheckboxBlankCircleOutline, mdiRepeat } from '@mdi/js';
  import { ApiError } from '$lib/api';
  import Icon from '$lib/components/Icon.svelte';
  import TaskDialog from '$lib/components/tasks/TaskDialog.svelte';
  import UndoBar from '$lib/components/tasks/UndoBar.svelte';
  import { iconPath } from '$lib/icons';
  import { atLeast, completeTask, createFeed, createTask, dueText, loadTaskList, needsAssignmentText, reopenTask, undoTask, type ListWithTasks, type Task } from '$lib/tasks';
  import type { WidgetProps } from '../contract';

  /**
   * `task_list`: the tasks of one list (config list_id) in the core's order
   * (overdue first, then by due date, undated last). Due dates are written
   * out ("heute", "überfällig seit 3 Tagen"), never only coloured. With
   * `complete` a circle ticks a task off, followed by "Rückgängig" for 10
   * seconds; with `edit` a field adds tasks and a click on one opens the
   * edit dialog. Without view on the list only "Keine Berechtigung" shows,
   * no list name.
   */
  let { config, host }: WidgetProps = $props();

  const UNDO_MS = 10000;

  const listId = $derived(typeof config.list_id === 'string' ? config.list_id : '');
  let showDone = $state(false);
  // A new source when the list or "Erledigte anzeigen" changes (both read here, so the source follows them).
  const feed = $derived.by(() => {
    const id = listId;
    const withDone = showDone;
    return createFeed(
      () => loadTaskList(id, withDone),
      (ids) => ids.includes(id)
    );
  });
  // While a new source loads (after "Erledigte anzeigen"), the list shown so far stays.
  let shown = $state<ListWithTasks | null>(null);
  $effect(() => {
    if ($feed.status !== 'loading') shown = $feed.data;
  });
  const data = $derived($feed.status === 'loading' && shown?.list.id === listId ? shown : $feed.data);
  const level = $derived(data?.list.level);
  // A plugin list whose plugin cannot be reached is read-only.
  const readOnly = $derived(data?.list.source_unavailable ?? false);
  const canComplete = $derived(atLeast(level, 'complete') && !readOnly);
  const canEdit = $derived(atLeast(level, 'edit') && !readOnly);
  const open = $derived(data?.tasks.filter((x) => !x.done_at) ?? []);
  const done = $derived(data?.tasks.filter((x) => x.done_at) ?? []);

  let newTitle = $state('');
  let busy = $state(false);
  let editing = $state<{ task: Task | null } | null>(null);
  /** The hint bar: the task just ticked off (undo possible) or a message. */
  let bar = $state<{ text: string; undoId?: string } | null>(null);
  let barTimer: ReturnType<typeof setTimeout> | undefined;

  function showBar(text: string, undoId?: string) {
    clearTimeout(barTimer);
    bar = { text, undoId };
    barTimer = setTimeout(() => (bar = null), UNDO_MS);
  }
  onDestroy(() => clearTimeout(barTimer));

  // The platform's date (its time zone), from the answer.
  const today = $derived(data?.today ?? '');
  const dayFormat = $derived(new Intl.DateTimeFormat(host.locale, { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' }));
  const formatDay = (d: string) => dayFormat.format(new Date(`${d}T00:00:00Z`));

  function failure(e: unknown): string {
    if (e instanceof ApiError && e.code === 'already_done') return host.t('tasks.list.already_done');
    if (e instanceof ApiError && e.code === 'undo_expired') return host.t('tasks.list.undo_expired');
    if (e instanceof ApiError && e.code === 'source_unavailable') return host.t('tasks.list.source_unavailable');
    if (e instanceof ApiError && e.code === 'source_error') return host.t('tasks.list.source_error');
    return host.t('tasks.list.action_failed');
  }

  async function act(fn: () => Promise<void>) {
    busy = true;
    try {
      await fn();
    } catch (e) {
      showBar(failure(e));
    } finally {
      busy = false;
      feed.reload();
    }
  }

  const complete = (task: Task) =>
    act(async () => {
      await completeTask(task.id, task.due_date);
      showBar(host.t('tasks.list.completed', { title: task.title }), task.id);
    });

  const undo = (id: string) =>
    act(async () => {
      clearTimeout(barTimer);
      bar = null;
      await undoTask(id);
    });

  const reopen = (task: Task) => act(async () => void (await reopenTask(task.id)));

  function add(e: Event) {
    e.preventDefault();
    const title = newTitle.trim();
    if (!title) return;
    void act(async () => {
      await createTask(listId, { title, notes: '', due_date: '', due_time: '', assignee_id: '', recurrence: null, rotation: [] });
      newTitle = '';
    });
  }

  const due = (task: Task) => dueText(host.t, task.due_date, task.due_time, today, task.overdue, formatDay);
</script>

<div class="tasks">
  {#if !listId}
    <p class="meta" role="status">{host.t('tasks.list.no_list')}</p>
  {:else if $feed.status === 'denied'}
    <p class="meta" role="status">{host.t('tasks.list.no_access')}</p>
  {:else if $feed.status === 'failed'}
    <p class="meta" role="status">{host.t('tasks.list.failed')}</p>
  {:else if data}
    <header>
      <Icon path={iconPath(data.list.icon)} size="1.2rem" />
      <h3>{data.list.name}</h3>
      <span class="meta counts">
        {data.list.overdue_count > 0
          ? host.t('tasks.list.counts_overdue', { open: data.list.open_count, overdue: data.list.overdue_count })
          : host.t('tasks.list.counts', { open: data.list.open_count })}
      </span>
    </header>

    {#if readOnly}
      <p class="meta" role="status">{host.t('tasks.list.source_unavailable_readonly')}</p>
    {/if}

    {#if canEdit}
      <form class="new" onsubmit={add}>
        <input type="text" maxlength="200" placeholder={host.t('tasks.list.new')} aria-label={host.t('tasks.list.new')} bind:value={newTitle} />
        <button type="submit" class="secondary" disabled={busy || !newTitle.trim()}>{host.t('tasks.list.add')}</button>
      </form>
    {/if}

    {#if open.length === 0}
      <p class="meta">{host.t('tasks.list.empty')}</p>
    {:else}
      <ul>
        {#each open as task (task.id)}
          <li class:overdue={task.overdue}>
            {#if canComplete}
              <button type="button" class="tick" disabled={busy} aria-label={host.t('tasks.list.complete', { title: task.title })} onclick={() => complete(task)}>
                <Icon path={mdiCheckboxBlankCircleOutline} size="1.4rem" />
              </button>
            {/if}
            <div class="body">
              {#if canEdit}
                <button type="button" class="title link" aria-label={host.t('tasks.list.edit', { title: task.title })} onclick={() => (editing = { task })}>{task.title}</button>
              {:else}
                <span class="title">{task.title}</span>
              {/if}
              <span class="info">
                {#if task.due_date}<span class="due">{due(task)}</span>{/if}
                {#if task.assignee_name}
                  <span class="who" title={host.t('tasks.list.assignee', { name: task.assignee_name })}>
                    <Icon path={mdiAccount} size="0.95rem" />{task.assignee_name}
                  </span>
                {/if}
                {#if task.needs_assignment}
                  <span class="needs" title={needsAssignmentText(host.t, task)}>{needsAssignmentText(host.t, task)}</span>
                {/if}
                {#if task.recurring}
                  <span class="rec"><Icon path={mdiRepeat} size="0.95rem" label={host.t('tasks.list.recurring')} /></span>
                {/if}
              </span>
            </div>
          </li>
        {/each}
      </ul>
    {/if}

    {#if showDone && done.length > 0}
      <ul class="done">
        {#each done as task (task.id)}
          <li>
            <Icon path={mdiCheckCircle} size="1.4rem" />
            <div class="body">
              <span class="title">{task.title}</span>
              <span class="info"><span>{host.t('tasks.list.done')}</span></span>
            </div>
            {#if canComplete}
              <button type="button" class="secondary small" disabled={busy} aria-label={host.t('tasks.list.reopen_title', { title: task.title })} onclick={() => reopen(task)}>
                {host.t('tasks.list.reopen')}
              </button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}

    <div class="foot">
      <button type="button" class="link" aria-pressed={showDone} onclick={() => (showDone = !showDone)}>
        {host.t(showDone ? 'tasks.list.hide_done' : 'tasks.list.show_done')}
      </button>
    </div>

    <!-- Always there: the live region announces what is put in. -->
    <UndoBar text={bar?.text ?? ''} {busy} onundo={bar?.undoId ? () => undo(bar?.undoId ?? '') : undefined} />
  {:else}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {/if}
</div>

{#if editing && data}
  <TaskDialog
    {listId}
    task={editing.task}
    plugin={data.list.source === 'plugin'}
    hasDueDates={data.list.has_due_dates}
    onclose={() => (editing = null)}
    onsaved={() => {
      editing = null;
      feed.reload();
    }}
    ondeleted={() => {
      editing = null;
      feed.reload();
    }}
  />
{/if}

<style>
  .tasks {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    overflow: auto;
  }
  .tasks > p {
    margin: 0;
  }
  header {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    flex-wrap: wrap;
  }
  h3 {
    margin: 0;
    font-size: var(--font-size-m);
  }
  .counts {
    margin-inline-start: auto;
  }
  .new {
    display: flex;
    gap: var(--space-2);
  }
  .new input {
    flex: 1;
    min-width: 0;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  li {
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
    padding: var(--space-1) 0;
    border-bottom: 1px solid var(--color-border-subtle);
  }
  .tick {
    background: none;
    color: var(--color-text-muted);
    padding: 0;
    display: inline-flex;
  }
  .tick:hover:not(:disabled) {
    color: var(--color-accent);
  }
  .body {
    flex: 1;
    min-width: 0;
    display: grid;
    gap: 2px;
  }
  .title {
    text-align: start;
    overflow-wrap: anywhere;
  }
  button.title {
    color: var(--color-text);
    text-decoration: none;
    padding: 0;
    font-weight: 400;
  }
  button.title:hover {
    text-decoration: underline;
  }
  .info {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1) var(--space-3);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .who,
  .rec {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
  .needs {
    padding: 0 var(--space-2);
    border: 1px solid var(--color-warn, currentColor);
    border-radius: var(--radius-s, 4px);
    color: var(--color-warn, inherit);
    font-weight: 600;
  }
  /* Overdue is also written out ("überfällig seit …"); the colour only adds to it. */
  .overdue .due {
    color: var(--color-problem);
    font-weight: 600;
  }
  .done .title {
    color: var(--color-text-muted);
    text-decoration: line-through;
  }
  .done :global(svg) {
    color: var(--color-ok);
  }
  .small {
    padding: var(--space-1) var(--space-2);
    font-size: var(--font-size-s);
  }
  .foot {
    margin-top: auto;
  }
  h3 {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title {
    overflow-wrap: anywhere;
  }
  @container tile (max-width: 19rem) {
    .info .who {
      display: none;
    }
    .counts {
      margin-inline-start: 0;
    }
  }
  /* One row high: the list's name and its counts only. */
  @container tile (max-height: 6.5rem) {
    .new,
    ul,
    .foot,
    .tasks > p.meta:not(:only-child) {
      display: none;
    }
    .tasks {
      justify-content: center;
    }
    header {
      flex-wrap: wrap;
      gap: 0 var(--space-2);
    }
    .counts {
      flex-basis: 100%;
      font-weight: 600;
      color: var(--color-text);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
  }
  @container tile (max-height: 6.5rem) and (max-width: 8rem) {
    .tasks {
      padding: var(--space-2);
    }
    header :global(svg) {
      display: none;
    }
    h3 {
      font-size: var(--font-size-s);
    }
  }
  /* Short (two rows): no "add" field, only the tasks. */
  @container tile (max-height: 11rem) {
    .new,
    .foot {
      display: none;
    }
  }
  @container tile (max-width: 8rem) {
    .tick :global(svg) {
      width: 1.1rem;
      height: 1.1rem;
    }
    .new {
      display: none;
    }
  }
</style>
