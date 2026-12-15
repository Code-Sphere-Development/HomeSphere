<script lang="ts">
  import { page } from '$app/state';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { accessSubjectName } from '$lib/admin/access';
  import {
    LEVELS,
    assignees,
    levelLabel,
    listAdminTaskLists,
    sameSubject,
    saveTaskListAccess,
    sortAccess,
    sourceLabel,
    syncTaskList,
    updateTaskList,
    type AdminTaskList,
    type TaskAccessEntry
  } from '$lib/admin/tasks';
  import { listAreasWithFloors, listRoles, listUsers, type AdminArea, type AdminUser, type Role } from '$lib/admin/types';
  import { compareNames, type Floor } from '$lib/floors';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { describeRule } from '$lib/recur/describe';
  import { dueText, loadTaskList, needsAssignmentText, taskDashboardPath, type Level, type Task } from '$lib/tasks';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /**
   * Verwaltung › Aufgaben › a list: its settings (name, symbol, room,
   * person, reminders), who may use it at which level, and its open tasks
   * read-only — they are kept on the Aufgaben dashboard.
   */
  const id = $derived(page.params.id ?? '');
  let list = $state<AdminTaskList | null>(null);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  const persons = $derived(assignees(users));
  let access = $state<TaskAccessEntry[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let form = $state({ name: '', icon: '', area_id: '', person_id: '', notify_due: true, digest: true, digest_time: '18:00' });
  let saved = $state(false);
  // The list's own settings are edited in a dialog; the page shows them read-only.
  let editOpen = $state(false);
  const act = new Act();

  let tasks = $state<Task[]>([]);
  let today = $state('');
  let tasksError = $state('');
  let dashboard = $state('');

  /** The grant dialog: a new entry (index -1) or the level of an existing one. */
  let editing = $state<null | { index: number; kind: 'user' | 'role'; subject: string; level: Level }>(null);
  const accessAct = new Act();
  const confirm = new Confirmer();

  async function syncNow() {
    if (await act.run(() => syncTaskList(id))) await load(id);
  }

  function adopt(l: AdminTaskList) {
    list = l;
    access = l.access;
    form = {
      name: l.name,
      icon: l.icon,
      area_id: l.area_id,
      person_id: l.person_id,
      notify_due: l.notify_due,
      digest: l.notify_overdue_time !== '',
      digest_time: l.notify_overdue_time || '18:00'
    };
  }

  async function load(listId: string) {
    loaded = false;
    try {
      let all: AdminTaskList[], rooms;
      [all, users, roles, rooms] = await Promise.all([listAdminTaskLists(), listUsers(), listRoles(), listAreasWithFloors()]);
      ({ areas, floors } = rooms);
      const l = all.find((x) => x.id === listId);
      if (l) adopt(l);
      else list = null;
      error = l ? '' : t('errors.not_found');
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
    if (list) void loadTasks(listId);
  }
  $effect(() => {
    void load(id);
  });

  async function loadTasks(listId: string) {
    try {
      const [res, path] = await Promise.all([loadTaskList(listId), taskDashboardPath()]);
      tasks = res.tasks;
      today = res.today;
      dashboard = path === '/' ? '' : path;
      tasksError = '';
    } catch (e) {
      tasksError = errorMessage(e);
    }
  }

  async function save(e: Event) {
    e.preventDefault();
    saved = false;
    const f = form;
    const ok = await act.run(async () => {
      const l = await updateTaskList(id, {
        name: f.name,
        icon: f.icon,
        area_id: f.area_id,
        person_id: f.person_id,
        notify_due: f.notify_due,
        notify_overdue_time: f.digest ? f.digest_time : ''
      });
      adopt({ ...l, access });
    });
    if (ok) {
      saved = true;
      editOpen = false;
    }
  }

  function openEdit() {
    if (list) adopt(list); // start from the stored values, not an abandoned edit
    act.error = '';
    saved = false;
    editOpen = true;
  }

  const areaName = (areaId: string) => areas.find((a) => a.id === areaId)?.name ?? t('admin.tasks.no_area');
  const personName = (personId: string) => persons.find((p) => p.id === personId)?.name ?? t('admin.tasks.no_person');
  const remindersText = (l: AdminTaskList) =>
    [l.notify_due ? t('admin.tasks.notify_due') : '', l.notify_overdue_time ? `${t('admin.tasks.digest_time')} ${l.notify_overdue_time}` : '']
      .filter(Boolean)
      .join(' · ') || '–';

  // Access list.

  const sortedUsers = $derived([...users].sort((a, b) => compareNames(a.display_name, b.display_name)));
  const sortedRoles = $derived([...roles].sort((a, b) => compareNames(a.name, b.name)));
  const subjectName = (e: TaskAccessEntry) => accessSubjectName(e, users, roles);
  const keyOf = (e: TaskAccessEntry) => `${e.user_id ?? ''}/${e.role_id ?? ''}`;
  const accessColumns = [
    {
      key: 'subject',
      label: t('admin.tasks.subject'),
      sortable: true,
      value: subjectName,
      sortValue: (e: TaskAccessEntry) => [e.user_id ? 0 : 1, subjectName(e)]
    },
    { key: 'level', label: t('admin.tasks.level'), sortable: true, value: (e: TaskAccessEntry) => levelLabel(e.level), sortValue: (e: TaskAccessEntry) => LEVELS.indexOf(e.level) }
  ];

  async function store(next: TaskAccessEntry[]): Promise<boolean> {
    return accessAct.run(async () => (access = await saveTaskListAccess(id, sortAccess(next, users, roles))));
  }

  async function saveEntry(e: Event) {
    e.preventDefault();
    const d = editing;
    if (!d) return;
    const entry: TaskAccessEntry = d.kind === 'user' ? { user_id: d.subject, level: d.level } : { role_id: d.subject, level: d.level };
    // A subject has one entry: a new one for a subject already listed replaces it.
    if (await store([...access.filter((x) => !sameSubject(x, entry)), entry])) editing = null;
  }

  async function removeEntry(e: TaskAccessEntry) {
    await store(access.filter((x) => !sameSubject(x, e)));
  }

  function editEntry(e: TaskAccessEntry) {
    accessAct.error = '';
    editing = { index: access.findIndex((x) => sameSubject(x, e)), kind: e.user_id ? 'user' : 'role', subject: e.user_id ?? e.role_id ?? '', level: e.level };
  }

  // Tasks (read-only).

  const dayFormat = $derived(new Intl.DateTimeFormat($locale, { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' }));
  const formatDay = (d: string) => dayFormat.format(new Date(`${d}T00:00:00Z`));
  /** "Zuweisung nötig": only the tasks nobody could be assigned to automatically. */
  let onlyNeeds = $state(false);
  const needsCount = $derived(tasks.filter((x) => x.needs_assignment).length);
  const shownTasks = $derived(onlyNeeds ? tasks.filter((x) => x.needs_assignment) : tasks);
  const taskColumns = [
    { key: 'title', label: t('admin.tasks.task'), sortable: true },
    {
      key: 'due',
      label: t('admin.tasks.due'),
      sortable: true,
      value: (x: Task) => dueText(t, x.due_date, x.due_time, today, x.overdue, formatDay),
      // overdue first (the earliest dates), undated last, then by title
      sortValue: (x: Task) => [x.due_date, x.due_time, x.title]
    },
    {
      key: 'assignee',
      label: t('admin.tasks.assignee'),
      sortable: true,
      value: (x: Task) => x.assignee_name || needsAssignmentText(t, x)
    },
    { key: 'recurrence', label: t('admin.tasks.recurrence'), value: (x: Task) => (x.recurrence ? describeRule(x.recurrence, t, $locale) : t('admin.tasks.once')) }
  ];
</script>

<svelte:head><title>{list?.name ?? t('admin.tasks.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{list?.name ?? t('admin.tasks.title')}</h1>
  {#if list}<div class="actions"><button type="button" onclick={openEdit}>{t('admin.edit')}</button></div>{/if}
</div>
{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if list}
  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  <dl class="card summary">
    <dt>{t('admin.tasks.name')}</dt><dd>{list.name}</dd>
    <dt>{t('admin.tasks.icon')}</dt><dd>{list.icon || '–'}</dd>
    <dt>{t('admin.tasks.area')}</dt><dd>{list.area_id ? areaName(list.area_id) : t('admin.tasks.no_area')}</dd>
    <dt>{t('admin.tasks.person')}</dt><dd>{list.person_id ? personName(list.person_id) : t('admin.tasks.no_person')}</dd>
    <dt>{t('admin.tasks.reminders')}</dt><dd>{remindersText(list)}</dd>
    {#if list.source === 'plugin'}
      <dt>{t('admin.tasks.source')}</dt><dd>{sourceLabel(list)}</dd>
    {/if}
  </dl>
  {#if list.source === 'plugin'}
    <p class="meta">{t('admin.tasks.plugin_hint')}</p>
    {#if list.source_unavailable || list.source_error}
      <p class="error" role="status">{t('admin.tasks.source_unreachable_readonly')}</p>
    {/if}
    <div class="actions">
      <button type="button" class="secondary" disabled={act.busy} onclick={syncNow}>{t('admin.tasks.sync_now')}</button>
    </div>
  {/if}

  <div class="head">
    <h2 class="title">{t('admin.tasks.access')}</h2>
    <button type="button" onclick={() => ((accessAct.error = ''), (editing = { index: -1, kind: 'user', subject: '', level: 'complete' }))}>
      {t('admin.tasks.add_access')}
    </button>
  </div>
  <p class="meta">{t('admin.tasks.access_hint')}</p>
  {#if accessAct.error && !editing}<p class="error" role="alert">{accessAct.error}</p>{/if}
  <DataTable
    columns={accessColumns}
    rows={access}
    rowKey={keyOf}
    defaultSort={{ key: 'subject', dir: 'asc' }}
    caption={t('admin.tasks.access')}
    empty={t('admin.tasks.admins_only')}
  >
    {#snippet actions(e)}
      <button type="button" class="secondary" onclick={() => editEntry(e)}>{t('admin.edit')}</button>
      <button
        type="button"
        class="danger"
        onclick={() => confirm.ask(t('admin.tasks.confirm_remove_access', { subject: subjectName(e) }), () => removeEntry(e), t('admin.delete'))}
      >
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>

  <div class="head">
    <h2 class="title">{t('admin.tasks.tasks')}</h2>
    {#if dashboard}<a href={dashboard}>{t('admin.tasks.open_dashboard')}</a>{/if}
  </div>
  <p class="meta">
    {#if dashboard}{t('admin.tasks.tasks_hint')}{:else}{t('admin.tasks.no_dashboard')} <a href="/admin/dashboards">{t('admin.dashboards.title')}</a>.{/if}
  </p>
  {#if tasksError}<p class="error" role="alert">{tasksError}</p>{/if}
  {#if needsCount > 0 || onlyNeeds}
    <label class="field inline">
      <input type="checkbox" bind:checked={onlyNeeds} /> {t('admin.tasks.needs_filter')} ({needsCount})
    </label>
    <p class="meta">{t('admin.tasks.assign_hint')}</p>
  {/if}
  <DataTable columns={taskColumns} rows={shownTasks} filtered={onlyNeeds} onreset={() => (onlyNeeds = false)} rowKey={(x) => x.id} defaultSort={{ key: 'due', dir: 'asc' }} caption={t('admin.tasks.tasks')} empty={t('admin.tasks.no_tasks')} />
{/if}

{#if editing}
  <Dialog title={editing.index < 0 ? t('admin.tasks.add_access') : t('admin.tasks.edit_access')} oncancel={() => (editing = null)}>
    <form onsubmit={saveEntry}>
      {#if editing.index < 0}
        <fieldset class="choices">
          <legend>{t('admin.grants.subject')}</legend>
          <label><input type="radio" bind:group={editing.kind} value="user" onchange={() => editing && (editing.subject = '')} /> {t('admin.grants.subject_user')}</label>
          <label><input type="radio" bind:group={editing.kind} value="role" onchange={() => editing && (editing.subject = '')} /> {t('admin.grants.subject_role')}</label>
        </fieldset>
        <label class="field">
          <span>{editing.kind === 'user' ? t('admin.grants.subject_user') : t('admin.grants.subject_role')}</span>
          <select bind:value={editing.subject} required>
            <option value="" disabled></option>
            {#if editing.kind === 'user'}
              {#each sortedUsers as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
            {:else}
              {#each sortedRoles as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
            {/if}
          </select>
        </label>
      {:else}
        <p>{subjectName(access[editing.index])}</p>
      {/if}
      <label class="field">
        <span>{t('admin.tasks.level')}</span>
        <select bind:value={editing.level}>
          {#each LEVELS as l (l)}<option value={l}>{levelLabel(l)}</option>{/each}
        </select>
      </label>
      <p class="meta">{t(`admin.tasks.level_hints.${editing.level}`)}</p>
      {#if accessAct.error}<p class="error" role="alert">{accessAct.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (editing = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={accessAct.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if editOpen && list}
  <Dialog title={t('admin.edit')} oncancel={() => (editOpen = false)}>
    <form class="settings" onsubmit={save}>
      <label class="field"><span>{t('admin.tasks.name')}</span><input bind:value={form.name} required /></label>
      <label class="field">
        <span>{t('admin.tasks.icon')}</span>
        <input bind:value={form.icon} autocomplete="off" placeholder="mdi:format-list-checks" />
      </label>
      <label class="field">
        <span>{t('admin.tasks.area')}</span>
        <select bind:value={form.area_id}>
          <option value="">{t('admin.tasks.no_area')}</option>
          <AreaOptions {areas} {floors} />
        </select>
      </label>
      <label class="field">
        <span>{t('admin.tasks.person')}</span>
        <select bind:value={form.person_id}>
          <option value="">{t('admin.tasks.no_person')}</option>
          {#each persons as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
        </select>
      </label>
      <fieldset class="reminders">
        <legend>{t('admin.tasks.reminders')}</legend>
        <label class="field inline"><input type="checkbox" bind:checked={form.notify_due} /> {t('admin.tasks.notify_due')}</label>
        <label class="field inline"><input type="checkbox" bind:checked={form.digest} /> {t('admin.tasks.digest')}</label>
        {#if form.digest}
          <label class="field"><span>{t('admin.tasks.digest_time')}</span><input type="time" bind:value={form.digest_time} required /></label>
        {/if}
        <p class="meta">{t('admin.tasks.reminders_hint')}</p>
      </fieldset>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="row">
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
        <button type="button" class="secondary" onclick={() => (editOpen = false)}>{t('common.cancel')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .settings {
    display: grid;
    gap: var(--space-3);
  }
  .summary {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-2) var(--space-4);
    margin: 0;
  }
  .summary dt {
    color: var(--color-text-muted);
  }
  .summary dd {
    margin: 0;
  }
  /* a group of the form, not a box of its own */
  .reminders {
    display: grid;
    gap: var(--space-2);
    margin: 0;
    padding: 0;
    border: 0;
  }
  .reminders legend {
    font-weight: 600;
    padding: 0;
    margin-bottom: var(--space-2);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    margin: var(--space-5) 0 var(--space-2);
  }
  .title {
    font-size: var(--font-size-l);
    margin: 0;
  }
</style>
