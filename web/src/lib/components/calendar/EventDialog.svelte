<script lang="ts">
  import { ApiError } from '$lib/api';
  import { createEvent, deleteEvent, updateEvent, type Calendar, type CalendarEvent, type EventInput } from '$lib/calendar/api';
  import { clockFormatter, colorOf, dayFormatter, eventTitle, firstDay, lastDay, timeText, writableCalendars } from '$lib/calendar/format';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { localDate } from '$lib/recur';
  import Dialog from '../Dialog.svelte';

  /**
   * An event: details, and with the right to change it (editable: one-off,
   * writable calendar, level edit) a form with title, all-day, start, end,
   * location and note; "Löschen" asks once more. event null creates one in
   * a calendar the viewer may write to (writable + edit, by name; only then
   * is the calendar chosen, events never move between calendars). Recurring
   * events and those of subscriptions are shown read-only with "In der
   * Kalender-App bearbeiten". The note is always shown as text, never HTML.
   * Times are wall times of the platform zone (the core reads them so).
   */
  let {
    event,
    calendars,
    day = '',
    onclose,
    onsaved,
    ondeleted
  }: {
    /** null: a new event. */
    event: CalendarEvent | null;
    /** The calendars the viewer may see. */
    calendars: Calendar[];
    /** The day a new event starts on ("": today). */
    day?: string;
    onclose: () => void;
    onsaved: () => void;
    ondeleted?: () => void;
  } = $props();

  const uid = `cal-${Math.random().toString(36).slice(2)}`;
  // svelte-ignore state_referenced_locally
  const opened = event;
  // svelte-ignore state_referenced_locally
  const choices = writableCalendars(calendars);
  // svelte-ignore state_referenced_locally
  const calendar = opened ? calendars.find((c) => c.id === opened.calendar_id) : undefined;
  const readOnly = !!opened && !opened.editable;
  /** The viewer could change it if it were not recurring or the calendar took changes. */
  const elsewhere = readOnly && calendar?.level === 'edit' && (!!opened?.recurring || !calendar.writable);

  /** The start of a new event: the next full hour today, else 09:00 of the day. */
  function newTimes(): { start: string; end: string } {
    const today = localDate();
    // svelte-ignore state_referenced_locally
    const d = day || today;
    let h = 9;
    if (d === today) h = Math.min(22, new Date().getHours() + 1);
    const pad = (n: number) => String(n).padStart(2, '0');
    return { start: `${d}T${pad(h)}:00`, end: `${d}T${pad(h + 1)}:00` };
  }

  const init = opened
    ? { start: opened.all_day ? opened.start : opened.start.slice(0, 16), end: opened.all_day ? opened.end : opened.end.slice(0, 16) }
    : newTimes();
  let title = $state(opened?.title ?? '');
  let allDay = $state(opened?.all_day ?? false);
  let start = $state(init.start);
  let end = $state(init.end);
  let location = $state(opened?.location ?? '');
  let description = $state(opened?.description ?? '');
  let calendarId = $state(choices[0]?.id ?? '');
  let busy = $state(false);
  let error = $state('');
  let confirmDelete = $state(false);

  /** Switching all-day keeps the days: dates alone, or 09:00–10:00 on them. */
  function setAllDay(on: boolean) {
    if (on === allDay) return;
    if (on) {
      start = start.slice(0, 10);
      end = end.slice(0, 10);
    } else {
      const s = start.slice(0, 10);
      const e = end.slice(0, 10) || s;
      start = `${s}T09:00`;
      end = `${e}T${e === s ? '10' : '09'}:00`;
    }
    allDay = on;
  }

  /** The first problem of the form, or "" (an all-day event may end on its first day). */
  function invalid(): string {
    if (!title.trim()) return t('calendar.dialog.title_required');
    if (!start || !end) return t('calendar.dialog.start_required');
    if (allDay ? end < start : end <= start) return t('calendar.dialog.end_before_start');
    if (!opened && !calendarId) return t('calendar.dialog.no_calendar');
    return '';
  }

  /** The calendar server failed: by its error class (an admin must fix the login; waiting helps when it is unreachable). */
  function remoteText(cls: string): string {
    switch (cls) {
      case 'auth':
      case 'secret_missing':
        return t('calendar.dialog.remote_auth');
      case 'timeout':
      case 'unreachable':
        return t('calendar.dialog.remote');
      default:
        return t('calendar.dialog.remote_failed');
    }
  }

  function failure(err: unknown): string {
    if (err instanceof ApiError) {
      switch (err.code) {
        case 'calendar_conflict':
          return t('calendar.dialog.conflict');
        case 'calendar_ambiguous':
          return t('calendar.dialog.ambiguous');
        case 'calendar_read_only':
          return t('calendar.dialog.read_only');
        case 'calendar_recurring':
          return t('calendar.dialog.recurring_error');
        case 'calendar_remote':
          return remoteText(err.errorClass);
        case 'invalid_input':
          return t('calendar.dialog.invalid');
      }
    }
    return errorMessage(err);
  }

  /**
   * Only what was edited against the event as opened (spec §6): a save
   * after calendar_conflict must not overwrite newer values of fields left
   * alone. A change of all-day sends start and end with it (the core needs
   * both then).
   */
  function changes(o: CalendarEvent, input: EventInput): Partial<EventInput> {
    const p: Partial<EventInput> = {};
    if (input.title !== o.title) p.title = input.title;
    if (input.location !== o.location) p.location = input.location;
    if (input.description !== o.description) p.description = input.description;
    const dayChanged = input.all_day !== o.all_day;
    if (dayChanged) p.all_day = input.all_day;
    if (dayChanged || start !== init.start) p.start = input.start;
    if (dayChanged || end !== init.end) p.end = input.end;
    return p;
  }

  async function save(e: Event) {
    e.preventDefault();
    error = invalid();
    if (error) return;
    const input: EventInput = {
      title: title.trim(),
      location: location.trim(),
      description,
      all_day: allDay,
      start: allDay ? start : `${start}:00`,
      end: allDay ? end : `${end}:00`
    };
    busy = true;
    try {
      if (opened) {
        const patch = changes(opened, input);
        if (Object.keys(patch).length > 0) await updateEvent(opened.calendar_id, opened.uid, patch);
      } else await createEvent(calendarId, input);
      onsaved();
    } catch (err) {
      error = `${t('calendar.dialog.save_failed')} ${failure(err)}`;
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!opened) return;
    if (!confirmDelete) {
      confirmDelete = true;
      return;
    }
    busy = true;
    error = '';
    try {
      await deleteEvent(opened.calendar_id, opened.uid);
      ondeleted?.();
    } catch (err) {
      error = `${t('calendar.dialog.delete_failed')} ${failure(err)}`;
    } finally {
      busy = false;
    }
  }

  const formatDay = $derived(dayFormatter($locale, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' }));
  const formatClock = $derived(clockFormatter($locale));
  /** "Mi., 26. Nov. 2026, 14:00 – 15:00" or, over several days, both ends. */
  const when = $derived.by(() => {
    if (!opened) return '';
    const a = firstDay(opened);
    const b = lastDay(opened);
    if (opened.all_day) return a === b ? `${formatDay(a)}, ${t('calendar.all_day')}` : `${formatDay(a)} – ${formatDay(b)}`;
    if (a === b) return `${formatDay(a)}, ${timeText(opened, t, formatClock)}`;
    return `${formatDay(a)}, ${formatClock(opened.start.slice(11, 16))} – ${formatDay(b)}, ${formatClock(opened.end.slice(11, 16))}`;
  });
  const dialogTitle = !opened ? 'calendar.dialog.new_title' : readOnly ? 'calendar.dialog.view_title' : 'calendar.dialog.edit_title';
</script>

<Dialog title={t(dialogTitle)} oncancel={onclose} wide closable>
  {#if opened && readOnly}
    <dl class="details">
      <dt>{t('calendar.dialog.title')}</dt>
      <dd class="name">{eventTitle(opened, t)}</dd>
      <dt>{t('calendar.dialog.when')}</dt>
      <dd>{when}</dd>
      {#if opened.location}
        <dt>{t('calendar.dialog.location')}</dt>
        <dd>{opened.location}</dd>
      {/if}
      {#if opened.description}
        <dt>{t('calendar.dialog.description')}</dt>
        <!-- Text only: a note is never rendered as HTML. -->
        <dd class="note">{opened.description}</dd>
      {/if}
      <dt>{t('calendar.dialog.calendar')}</dt>
      <dd class="cal"><span class="dot" style:background={colorOf(opened.color, opened.calendar_id)} aria-hidden="true"></span>{opened.calendar_name}</dd>
    </dl>
    {#if opened.recurring}<p class="meta">{t('calendar.dialog.recurring')}</p>{/if}
    {#if elsewhere}
      <p class="hint" role="note">
        {opened.recurring ? t('calendar.dialog.read_only_recurring') : t('calendar.dialog.read_only_calendar')}
        <strong>{t('calendar.dialog.edit_in_app')}</strong>
      </p>
    {/if}
  {:else}
    <form id="{uid}-form" class="form" onsubmit={save} novalidate>
      <label class="field" for="{uid}-title">
        <span>{t('calendar.dialog.title')}</span>
        <input id="{uid}-title" type="text" maxlength="200" required bind:value={title} />
      </label>
      <label class="check">
        <input type="checkbox" checked={allDay} onchange={(e) => setAllDay(e.currentTarget.checked)} />
        <span>{t('calendar.dialog.all_day')}</span>
      </label>
      <div class="row">
        <label class="field" for="{uid}-start">
          <span>{t('calendar.dialog.start')}</span>
          {#if allDay}
            <input id="{uid}-start" type="date" required bind:value={start} />
          {:else}
            <input id="{uid}-start" type="datetime-local" required bind:value={start} />
          {/if}
        </label>
        <label class="field" for="{uid}-end">
          <span>{t('calendar.dialog.end')}</span>
          {#if allDay}
            <input id="{uid}-end" type="date" required bind:value={end} />
          {:else}
            <input id="{uid}-end" type="datetime-local" required bind:value={end} />
          {/if}
        </label>
      </div>
      <label class="field" for="{uid}-location">
        <span>{t('calendar.dialog.location')}</span>
        <input id="{uid}-location" type="text" maxlength="500" bind:value={location} />
      </label>
      <label class="field" for="{uid}-description">
        <span>{t('calendar.dialog.description')}</span>
        <textarea id="{uid}-description" rows="3" maxlength="4000" bind:value={description}></textarea>
      </label>
      {#if opened}
        <p class="cal meta"><span class="dot" style:background={colorOf(opened.color, opened.calendar_id)} aria-hidden="true"></span>{opened.calendar_name}</p>
      {:else}
        <label class="field" for="{uid}-calendar">
          <span>{t('calendar.dialog.calendar')}</span>
          <select id="{uid}-calendar" value={calendarId} onchange={(e) => (calendarId = e.currentTarget.value)}>
            {#each choices as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
          </select>
        </label>
      {/if}
      {#if error}<p class="error" role="alert">{error}</p>{/if}
    </form>
  {/if}

  {#snippet footer()}
    {#if readOnly}
      <button type="button" class="secondary act" onclick={onclose}>{t('common.close')}</button>
    {:else}
      {#if opened}
        <button type="button" class="danger remove" disabled={busy} onclick={remove}>
          {confirmDelete ? t('calendar.dialog.delete_confirm') : t('calendar.dialog.delete')}
        </button>
      {/if}
      <button type="button" class="secondary act" onclick={onclose}>{t('common.cancel')}</button>
      <button type="submit" class="act" form="{uid}-form" disabled={busy}>{t('calendar.dialog.save')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .form {
    display: grid;
    gap: var(--space-3);
  }
  .field {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
  }
  .check {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }
  .row .field {
    flex: 1 1 12rem;
  }
  .details {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-2) var(--space-4);
    margin: 0 0 var(--space-3);
  }
  dt {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .name {
    font-weight: 600;
  }
  .note {
    white-space: pre-wrap;
  }
  .cal {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    margin: 0;
  }
  .dot {
    flex: none;
    width: 0.75rem;
    height: 0.75rem;
    border-radius: 50%;
  }
  .hint,
  .meta,
  .error {
    margin: 0 0 var(--space-2);
  }
  .remove {
    margin-inline-end: auto;
  }
  @media (max-width: 600px) {
    .details {
      grid-template-columns: 1fr;
      gap: var(--space-1);
    }
    dd + dt {
      margin-top: var(--space-2);
    }
    .remove {
      flex: 1 0 100%;
      margin: 0;
    }
    .act {
      flex: 1 1 0;
    }
  }
</style>
