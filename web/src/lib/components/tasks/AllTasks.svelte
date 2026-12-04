<script lang="ts">
  import { onDestroy } from 'svelte';
  import { mdiAccount, mdiCheckCircle, mdiCheckboxBlankCircleOutline, mdiRepeat } from '@mdi/js';
  import { ApiError } from '$lib/api';
  import Icon from '$lib/components/Icon.svelte';
  import { session } from '$lib/stores/session';
  import {
    atLeast,
    canAddTo,
    completeTask,
    createFeed,
    createTask,
    dueText,
    groupByDue,
    groupByList,
    lastUsedList,
    listColor,
    loadAllTasks,
    needsAssignmentText,
    pickTargetList,
    rememberList,
    reopenTask,
    undoTask,
    type AllTasks,
    type Task,
    type TaskList
  } from '$lib/tasks';
  import TaskDialog from './TaskDialog.svelte';
  import UndoBar from './UndoBar.svelte';

  /**
   * "Alle Aufgaben": the tasks of every list the viewer may see (local and
   * plugin lists, the core filters by the viewer's rights) in one view,
   * grouped by list or by due date, each task naming its list (colour dot
   * and name), with a filter chip per list. Overdue ones come first, then
   * by due date, then by title. Ticking off (with "Rückgängig"), editing
   * and adding work in place; a new task asks for its list (the last used
   * one, else the configured default, else the first one the viewer may
   * add to). Lists are managed in Verwaltung › Aufgaben (administrators).
   */
  let {
    t,
    locale,
    listIds = [],
    defaultListId = ''
  }: {
    t: (key: string, params?: Record<string, string | number>) => string;
    locale: string;
    /** Only these lists (empty: all the viewer may see). */
    listIds?: string[];
    /** The list new tasks go to when none was used before. */
    defaultListId?: string;
  } = $props();

  const UNDO_MS = 10000;
  const GROUP_KEY = 'tasks.all.group';

  function storedGroup(): 'list' | 'due' {
    try {
      return localStorage.getItem(GROUP_KEY) === 'due' ? 'due' : 'list';
    } catch {
      return 'list';
    }
  }

  let group = $state<'list' | 'due'>(storedGroup());
  let showDone = $state(false);
  /** The lists the chips narrow to (none chosen: all). */
  let chosen = $state<string[]>([]);

  function setGroup(g: 'list' | 'due') {
    group = g;
    try {
      localStorage.setItem(GROUP_KEY, g);
    } catch {
      // the choice just is not remembered
    }
  }

  const feed = $derived.by(() => {
    const ids = [...listIds];
    const withDone = showDone;
    return createFeed(
      () => loadAllTasks(ids, withDone),
      () => true
    );
  });
  // While a new source loads (after "Erledigte anzeigen"), what was shown stays.
  let shown = $state<AllTasks | null>(null);
  $effect(() => {
    if ($feed.status !== 'loading') shown = $feed.data;
  });
  const data = $derived($feed.status === 'loading' ? shown : $feed.data);
  const lists = $derived(data?.lists ?? []);
  const byId = $derived(new Map(lists.map((l) => [l.id, l])));
  const today = $derived(data?.today ?? '');
  const isAdmin = $derived($session.state?.user?.is_admin ?? false);

  /** "Zuweisung nötig": only the tasks nobody could be assigned to automatically. */
  let onlyNeeds = $state(false);
  const needsCount = $derived((data?.tasks ?? []).filter((x) => !x.done_at && x.needs_assignment).length);
  const visibleTasks = $derived(
    (data?.tasks ?? []).filter((x) => (chosen.length === 0 || chosen.includes(x.list_id)) && (!onlyNeeds || x.needs_assignment))
  );
  const open = $derived(visibleTasks.filter((x) => !x.done_at));
  const groups = $derived(group === 'due' ? groupByDue(visibleTasks, today) : groupByList(visibleTasks, lists));
  const overdueCount = $derived(open.filter((x) => x.overdue).length);
  const writable = $derived(lists.filter(canAddTo));

  // The list a new task goes to: kept while it stays possible.
  let target = $state('');
  $effect(() => {
    if (!writable.some((l) => l.id === target)) target = pickTargetList(writable, lastUsedList(), defaultListId);
  });

  function toggleChip(id: string) {
    chosen = chosen.includes(id) ? chosen.filter((x) => x !== id) : [...chosen, id];
  }

  let newTitle = $state('');
  let busy = $state(false);
  let editing = $state<{ task: Task } | null>(null);
  let bar = $state<{ text: string; undoId?: string } | null>(null);
  let barTimer: ReturnType<typeof setTimeout> | undefined;

  function showBar(text: string, undoId?: string) {
    clearTimeout(barTimer);
    bar = { text, undoId };
    barTimer = setTimeout(() => (bar = null), UNDO_MS);
  }
  onDestroy(() => clearTimeout(barTimer));

  const dayFormat = $derived(new Intl.DateTimeFormat(locale, { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' }));
  const formatDay = (d: string) => dayFormat.format(new Date(`${d}T00:00:00Z`));
  const due = (task: Task) => dueText(t, task.due_date, task.due_time, today, task.overdue, formatDay);

  const listOf = (task: Task): TaskList | undefined => byId.get(task.list_id);
  const canComplete = (task: Task) => atLeast(listOf(task)?.level, 'complete') && !listOf(task)?.source_unavailable;
  const canEdit = (task: Task) => atLeast(listOf(task)?.level, 'edit') && !listOf(task)?.source_unavailable;

  function failure(e: unknown): string {
    if (e instanceof ApiError && e.code === 'already_done') return t('tasks.list.already_done');
    if (e instanceof ApiError && e.code === 'undo_expired') return t('tasks.list.undo_expired');
    if (e instanceof ApiError && e.code === 'source_unavailable') return t('tasks.list.source_unavailable');
    if (e instanceof ApiError && e.code === 'source_error') return t('tasks.list.source_error');
    return t('tasks.list.action_failed');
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
      showBar(t('tasks.list.completed', { title: task.title }), task.id);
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
    const listId = target;
    if (!title || !listId) return;
    void act(async () => {
      await createTask(listId, { title, notes: '', due_date: '', due_time: '', assignee_id: '', recurrence: null, rotation: [] });
      rememberList(listId);
      newTitle = '';
    });
  }

  function heading(key: string): string {
    if (key.startsWith('due:')) return t(`tasks.all.due_${key.slice(4)}`);
    return byId.get(key.slice(5))?.name ?? '';
  }
</script>

<div class="all">
  {#if $feed.status === 'denied'}
    <p class="meta" role="status">{t('tasks.list.no_access')}</p>
  {:else if $feed.status === 'failed'}
    <p class="meta" role="status">{t('tasks.list.failed')}</p>
  {:else if data}
    <header>
      <h3>{t('tasks.all.title')}</h3>
      <span class="meta counts">
        {overdueCount > 0 ? t('tasks.list.counts_overdue', { open: open.length, overdue: overdueCount }) : t('tasks.list.counts', { open: open.length })}
      </span>
      {#if isAdmin}
        <a class="manage" href="/admin/tasks">{t('tasks.all.manage')}</a>
      {/if}
    </header>

    {#if lists.length === 0}
      <p class="meta">{t('tasks.all.no_lists')}</p>
    {:else}
      <div class="toolbar">
        <div class="seg" role="group" aria-label={t('tasks.all.group_by')}>
          <button type="button" class="secondary small" aria-pressed={group === 'list'} onclick={() => setGroup('list')}>{t('tasks.all.by_list')}</button>
          <button type="button" class="secondary small" aria-pressed={group === 'due'} onclick={() => setGroup('due')}>{t('tasks.all.by_due')}</button>
        </div>
        {#if needsCount > 0 || onlyNeeds}
          <button type="button" class="chip needs-chip" aria-pressed={onlyNeeds} onclick={() => (onlyNeeds = !onlyNeeds)}>
            {t('tasks.all.needs_filter')} ({needsCount})
          </button>
        {/if}
        {#if lists.length > 1}
          <div class="chips" role="group" aria-label={t('tasks.all.filter')}>
            {#each lists as l (l.id)}
              <button type="button" class="chip" aria-pressed={chosen.includes(l.id)} onclick={() => toggleChip(l.id)}>
                <span class="dot" style:background={listColor(l.id)} aria-hidden="true"></span>{l.name}
              </button>
            {/each}
          </div>
        {/if}
      </div>

      {#if writable.length > 0}
        <form class="new" onsubmit={add}>
          <input type="text" maxlength="200" placeholder={t('tasks.list.new')} aria-label={t('tasks.list.new')} bind:value={newTitle} />
          {#if writable.length > 1}
            <select aria-label={t('tasks.all.target')} bind:value={target}>
              {#each writable as l (l.id)}<option value={l.id}>{l.name}</option>{/each}
            </select>
          {/if}
          <button type="submit" class="secondary" disabled={busy || !newTitle.trim() || !target}>{t('tasks.list.add')}</button>
        </form>
      {/if}

      {#if groups.length === 0}
        <p class="meta">{t('tasks.list.empty')}</p>
      {:else}
        {#each groups as g (g.key)}
          <section>
            <h4>
              {#if g.key.startsWith('list:')}<span class="dot" style:background={listColor(g.key.slice(5))} aria-hidden="true"></span>{/if}
              {heading(g.key)}
              <span class="meta">{g.tasks.length}</span>
            </h4>
            <ul>
              {#each g.tasks as task (task.id)}
                {@const l = listOf(task)}
                {#if task.done_at}
                  <li class="doneitem">
                    <Icon path={mdiCheckCircle} size="1.4rem" />
                    <div class="body">
                      <span class="title">{task.title}</span>
                      <span class="info">
                        <span>{t('tasks.list.done')}</span>
                        {#if l}<span class="list"><span class="dot" style:background={listColor(l.id)} aria-hidden="true"></span>{l.name}</span>{/if}
                      </span>
                    </div>
                    {#if canComplete(task)}
                      <button type="button" class="secondary small" disabled={busy} aria-label={t('tasks.list.reopen_title', { title: task.title })} onclick={() => reopen(task)}>
                        {t('tasks.list.reopen')}
                      </button>
                    {/if}
                  </li>
                {:else}
                  <li class:overdue={task.overdue}>
                    {#if canComplete(task)}
                      <button type="button" class="tick" disabled={busy} aria-label={t('tasks.list.complete', { title: task.title })} onclick={() => complete(task)}>
                        <Icon path={mdiCheckboxBlankCircleOutline} size="1.4rem" />
                      </button>
                    {/if}
                    <div class="body">
                      {#if canEdit(task)}
                        <button type="button" class="title link" aria-label={t('tasks.list.edit', { title: task.title })} onclick={() => (editing = { task })}>{task.title}</button>
                      {:else}
                        <span class="title">{task.title}</span>
                      {/if}
                      <span class="info">
                        {#if task.due_date}<span class="due">{due(task)}</span>{/if}
                        {#if l && group === 'due'}
                          <span class="list"><span class="dot" style:background={listColor(l.id)} aria-hidden="true"></span>{l.name}</span>
                        {/if}
                        {#if task.assignee_name}
                          <span class="who" title={t('tasks.list.assignee', { name: task.assignee_name })}>
                            <Icon path={mdiAccount} size="0.95rem" />{task.assignee_name}
                          </span>
                        {/if}
                        {#if task.needs_assignment}
                          <span class="needs" title={needsAssignmentText(t, task)}>{needsAssignmentText(t, task)}</span>
                        {/if}
                        {#if task.recurring}
                          <span class="rec"><Icon path={mdiRepeat} size="0.95rem" label={t('tasks.list.recurring')} /></span>
                        {/if}
                      </span>
                    </div>
                  </li>
                {/if}
              {/each}
            </ul>
          </section>
        {/each}
      {/if}

      <div class="foot">
        <button type="button" class="link" aria-pressed={showDone} onclick={() => (showDone = !showDone)}>
          {t(showDone ? 'tasks.list.hide_done' : 'tasks.list.show_done')}
        </button>
      </div>
    {/if}

    <!-- Always there: the live region announces what is put in. -->
    <UndoBar text={bar?.text ?? ''} {busy} onundo={bar?.undoId ? () => undo(bar?.undoId ?? '') : undefined} />
  {:else}
    <p class="meta" role="status">{t('common.loading')}</p>
  {/if}
</div>

{#if editing}
  {@const el = byId.get(editing.task.list_id)}
  <TaskDialog
    listId={editing.task.list_id}
    task={editing.task}
    plugin={el?.source === 'plugin'}
    hasDueDates={el?.has_due_dates ?? true}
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
  .all {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    overflow: auto;
  }
  .all > p {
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
  h4 {
    margin: var(--space-2) 0 var(--space-1);
    font-size: var(--font-size-s);
    display: flex;
    align-items: center;
    gap: var(--space-1);
  }
  .counts {
    margin-inline-start: auto;
  }
  .toolbar {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .seg,
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .seg button[aria-pressed='true'],
  .chip[aria-pressed='true'] {
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    padding: 2px var(--space-2);
    border-radius: 999px;
    font-size: var(--font-size-s);
  }
  .dot {
    display: inline-block;
    width: 0.7rem;
    height: 0.7rem;
    border-radius: 50%;
    flex: none;
  }
  .list {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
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
  .doneitem .title {
    color: var(--color-text-muted);
    text-decoration: line-through;
  }
  .doneitem :global(svg) {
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
  @container tile (max-height: 11rem) {
    .toolbar,
    .new,
    .foot {
      display: none;
    }
  }
  /* One row high: the header with its counts only. */
  @container tile (max-height: 6.5rem) {
    section,
    .manage,
    .all > p:not(:only-child) {
      display: none;
    }
    .all {
      justify-content: center;
      overflow: hidden;
    }
    .counts {
      margin-inline-start: 0;
      flex-basis: 100%;
      font-weight: 600;
    }
  }
  @container tile (max-width: 8rem) {
    .all {
      padding: var(--space-2);
    }
    header :global(svg) {
      display: none;
    }
    h3 {
      font-size: var(--font-size-s);
    }
  }
</style>
