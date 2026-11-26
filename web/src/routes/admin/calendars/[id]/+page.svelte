<script lang="ts">
  import { page } from '$app/state';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { accessSubjectName } from '$lib/admin/access';
  import {
    CALENDAR_LEVELS,
    calendarErrorMessage,
    levelLabel,
    listCalendarSources,
    loadCalendarAccess,
    problemText,
    sameSubject,
    saveCalendarAccess,
    sortAccess,
    updateCalendar,
    type AdminCalendar,
    type CalendarAccessEntry,
    type CalendarLevel,
    type CalendarSource
  } from '$lib/admin/calendars';
  import { listRoles, listUsers, type AdminUser, type Role } from '$lib/admin/types';
  import { compareNames } from '$lib/floors';
  import { t } from '$lib/i18n';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /**
   * Verwaltung › Kalender › a calendar: name and colour, and who may use
   * it at which level (view, edit).
   */
  const id = $derived(page.params.id ?? '');
  let calendar = $state<AdminCalendar | null>(null);
  let source = $state<CalendarSource | null>(null);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let access = $state<CalendarAccessEntry[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let form = $state({ name: '', color: '#3b82f6', auto: true });
  let saved = $state(false);
  let editOpen = $state(false);
  const act = new Act(calendarErrorMessage);

  /** The grant dialog: a new entry (index -1) or the level of an existing one. */
  let editing = $state<null | { index: number; kind: 'user' | 'role'; subject: string; level: CalendarLevel }>(null);
  const accessAct = new Act(calendarErrorMessage);
  const confirm = new Confirmer();

  function adopt(c: AdminCalendar) {
    calendar = c;
    form = { name: c.name, color: c.color || '#3b82f6', auto: c.color === '' };
  }

  async function load(calId: string) {
    loaded = false;
    try {
      let sources: CalendarSource[];
      [sources, users, roles, access] = await Promise.all([listCalendarSources(), listUsers(), listRoles(), loadCalendarAccess(calId)]);
      const src = sources.find((s) => s.calendars.some((c) => c.id === calId));
      const c = src?.calendars.find((x) => x.id === calId);
      source = src ?? null;
      if (c) adopt(c);
      else calendar = null;
      error = c ? '' : t('admin.calendars.not_found');
    } catch (e) {
      error = calendarErrorMessage(e);
    }
    loaded = true;
  }
  $effect(() => {
    void load(id);
  });

  async function save(e: Event) {
    e.preventDefault();
    saved = false;
    const f = form;
    const ok = await act.run(async () => adopt({ ...(await updateCalendar(id, { name: f.name.trim(), color: f.auto ? '' : f.color })), problems: calendar?.problems }));
    if (ok) {
      saved = true;
      editOpen = false;
    }
  }

  function openEdit() {
    if (calendar) adopt(calendar);
    act.error = '';
    saved = false;
    editOpen = true;
  }

  // Access list.

  const sortedUsers = $derived([...users].sort((a, b) => compareNames(a.display_name, b.display_name)));
  const sortedRoles = $derived([...roles].sort((a, b) => compareNames(a.name, b.name)));
  const subjectName = (e: CalendarAccessEntry) => accessSubjectName(e, users, roles);
  const keyOf = (e: CalendarAccessEntry) => `${e.user_id ?? ''}/${e.role_id ?? ''}`;
  const accessColumns = [
    {
      key: 'subject',
      label: t('admin.calendars.subject'),
      sortable: true,
      value: subjectName,
      sortValue: (e: CalendarAccessEntry) => [e.user_id ? 0 : 1, subjectName(e)]
    },
    { key: 'level', label: t('admin.calendars.level'), sortable: true, value: (e: CalendarAccessEntry) => levelLabel(e.level), sortValue: (e: CalendarAccessEntry) => CALENDAR_LEVELS.indexOf(e.level) }
  ];

  async function store(next: CalendarAccessEntry[]): Promise<boolean> {
    return accessAct.run(async () => (access = await saveCalendarAccess(id, sortAccess(next, users, roles))));
  }

  async function saveEntry(e: Event) {
    e.preventDefault();
    const d = editing;
    if (!d) return;
    const entry: CalendarAccessEntry = d.kind === 'user' ? { user_id: d.subject, level: d.level } : { role_id: d.subject, level: d.level };
    // A subject has one entry: a new one for a subject already listed replaces it.
    if (await store([...access.filter((x) => !sameSubject(x, entry)), entry])) editing = null;
  }

  async function removeEntry(e: CalendarAccessEntry) {
    await store(access.filter((x) => !sameSubject(x, e)));
  }

  function editEntry(e: CalendarAccessEntry) {
    accessAct.error = '';
    editing = { index: access.findIndex((x) => sameSubject(x, e)), kind: e.user_id ? 'user' : 'role', subject: e.user_id ?? e.role_id ?? '', level: e.level };
  }

  const problemList = $derived((calendar?.problems ?? []).map(problemText).filter(Boolean));
</script>

<svelte:head><title>{calendar?.name ?? t('admin.calendars.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{calendar?.name ?? t('admin.calendars.title')}</h1>
  {#if calendar}<div class="actions"><button type="button" onclick={openEdit}>{t('admin.edit')}</button></div>{/if}
</div>
{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if calendar}
  {#if source}
    <p class="meta">{t('admin.calendars.calendar_source')}: <a href="/admin/calendars/sources/{encodeURIComponent(source.id)}">{source.name}</a></p>
  {/if}
  {#if problemList.length > 0}<p class="meta" data-testid="calendar-problems">{t('admin.calendars.problems')}: {problemList.join(', ')}</p>{/if}

  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  <dl class="card summary">
    <dt>{t('admin.calendars.calendar_name')}</dt><dd>{calendar.name}</dd>
    <dt>{t('admin.calendars.calendar_color')}</dt>
    <dd>
      {#if calendar.color}<span class="swatch" style:background={calendar.color}></span> {calendar.color}{:else}{t('admin.calendars.calendar_color_auto')}{/if}
    </dd>
  </dl>
  {#if editOpen}
    <Dialog title={t('admin.edit')} oncancel={() => (editOpen = false)}>
      <form class="settings" onsubmit={save}>
        <label class="field"><span>{t('admin.calendars.calendar_name')}</span><input bind:value={form.name} required autocomplete="off" /></label>
        <div class="field">
          <label for="calendar-color"><span>{t('admin.calendars.calendar_color')}</span></label>
          <input id="calendar-color" type="color" bind:value={form.color} disabled={form.auto} />
          <label class="field inline"><input type="checkbox" bind:checked={form.auto} /> {t('admin.calendars.calendar_color_auto')}</label>
        </div>
        {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
        <div class="actions">
          <button type="button" class="secondary" onclick={() => (editOpen = false)}>{t('common.cancel')}</button>
          <button type="submit" disabled={act.busy}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  {/if}

  <div class="head">
    <h2 class="title">{t('admin.calendars.access')}</h2>
    <button type="button" onclick={() => ((accessAct.error = ''), (editing = { index: -1, kind: 'user', subject: '', level: 'view' }))}>
      {t('admin.calendars.add_access')}
    </button>
  </div>
  <p class="meta">{t('admin.calendars.access_hint')}</p>
  {#if accessAct.error && !editing}<p class="error" role="alert">{accessAct.error}</p>{/if}
  <DataTable
    columns={accessColumns}
    rows={access}
    rowKey={keyOf}
    defaultSort={{ key: 'subject', dir: 'asc' }}
    caption={t('admin.calendars.access')}
    empty={t('admin.calendars.admins_only')}
  >
    {#snippet actions(e)}
      <button type="button" class="secondary" onclick={() => editEntry(e)}>{t('admin.edit')}</button>
      <button
        type="button"
        class="danger"
        onclick={() => confirm.ask(t('admin.calendars.confirm_remove_access', { subject: subjectName(e) }), () => removeEntry(e), t('admin.delete'))}
      >
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>
{/if}

{#if editing}
  <Dialog title={editing.index < 0 ? t('admin.calendars.add_access') : t('admin.calendars.edit_access')} oncancel={() => (editing = null)}>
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
        <span>{t('admin.calendars.level')}</span>
        <select bind:value={editing.level}>
          {#each CALENDAR_LEVELS as l (l)}<option value={l}>{levelLabel(l)}</option>{/each}
        </select>
      </label>
      <p class="meta">{t(`admin.calendars.level_hints.${editing.level}`)}</p>
      {#if accessAct.error}<p class="error" role="alert">{accessAct.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (editing = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={accessAct.busy}>{t('common.save')}</button>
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
  .swatch {
    display: inline-block;
    width: 1em;
    height: 1em;
    border-radius: 0.25em;
    vertical-align: -0.15em;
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
