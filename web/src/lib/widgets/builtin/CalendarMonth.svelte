<script lang="ts">
  import { mdiChevronLeft, mdiChevronRight } from '@mdi/js';
  import { addDays } from '$lib/recur';
  import type { CalendarEvent } from '$lib/calendar/api';
  import {
    addMonths,
    clockFormatter,
    clockOf,
    colorOf,
    dayFormatter,
    eventTitle,
    eventsOn,
    firstDay,
    monthGrid,
    monthOf,
    timeText,
    writableCalendars
  } from '$lib/calendar/format';
  import { configIds, createCalendarFeed, now, widgetCalendars, type CalendarData } from '$lib/calendar/store.svelte';
  import { filterEvents, followsSelection, hiddenCalendars } from '$lib/calendar/selection';
  import Dialog from '$lib/components/Dialog.svelte';
  import EventDialog from '$lib/components/calendar/EventDialog.svelte';
  import EventRow from '$lib/components/calendar/EventRow.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import type { WidgetProps } from '../contract';

  /**
   * `calendar_month` (Monat): a month grid Monday to Sunday over the
   * calendars of calendar_ids (none: all the viewer sees). A day shows up to
   * three events as lines, then "+2 weitere"; an event over several days
   * shows on each of them. Months page back and forth, "Heute" returns. A
   * click on a day lists its events (time, title, calendar name with colour
   * dot); a click on one opens the event dialog. Narrow (phones, tiles below
   * six columns): dots in the grid, the chosen day's list below it.
   * `show_calendar` (default true) shows or hides the calendar in those lists.
   */
  let { config, size, formFactor, host }: WidgetProps = $props();

  const LINES = 3;

  const ids = $derived(configIds(config));
  const narrow = $derived(formFactor === 'phone' || size.w < 6);
  /** The month shown (YYYY-MM-01), "" for the current one. */
  let month = $state('');
  const feed = $derived.by(() => {
    const m = month;
    return createCalendarFeed((today) => {
      const weeks = monthGrid(m || monthOf(today));
      return { from: weeks[0][0], to: addDays(weeks[weeks.length - 1][6], 1) };
    }, ids);
  });
  // While another month loads, the one shown so far stays.
  let shown = $state<CalendarData | null>(null);
  $effect(() => {
    if ($feed.status !== 'loading') shown = $feed.data;
  });
  const data = $derived($feed.data ?? shown);
  const today = $derived(data?.today ?? '');
  const current = $derived(month || (today ? monthOf(today) : ''));
  const weeks = $derived(current ? monthGrid(current) : []);
  // follow_selection (Kalender dashboard): only the calendars chosen in the selection chip.
  const hidden = $derived(followsSelection(config) ? $hiddenCalendars : []);
  const events = $derived(filterEvents(data?.events ?? [], hidden));
  /** The widget's own calendars: "+ Termin" and the dialog offer only these. */
  const own = $derived(data ? widgetCalendars(data.calendars, ids) : []);
  const canAdd = $derived(writableCalendars(own).length > 0);

  /** The chosen day (narrow list, day dialog); "" : today or the 1st of the month shown. */
  let picked = $state('');
  // A day of the neighbouring months shown in the grid counts too.
  const selected = $derived(
    picked && weeks.some((w) => w.includes(picked)) ? picked : today.slice(0, 7) === current.slice(0, 7) ? today : current
  );
  let dayOpen = $state(false);
  /** The open event dialog: an event, or null for a new one. */
  let dialog = $state<{ event: CalendarEvent | null; day: string } | null>(null);

  const monthTitle = $derived(dayFormatter(host.locale, { month: 'long', year: 'numeric' }));
  const weekdayName = $derived(dayFormatter(host.locale, { weekday: 'short' }));
  const longDay = $derived(dayFormatter(host.locale, { weekday: 'long', day: 'numeric', month: 'long' }));
  const formatClock = $derived(clockFormatter(host.locale));

  function go(delta: number) {
    month = addMonths(current, delta);
    picked = '';
  }
  function goToday() {
    month = '';
    picked = '';
  }
  function pick(day: string) {
    picked = day;
    if (!narrow) dayOpen = true;
  }
  function dayLabel(day: string, n: number): string {
    const date = longDay(day) + (day === today ? `, ${host.t('calendar.today')}` : '');
    if (n === 0) return host.t('calendar.month.day_none', { date });
    return n === 1 ? host.t('calendar.month.day_one', { date }) : host.t('calendar.month.day', { date, n });
  }
  /** The short time before a line: the start of a timed event on its first day. */
  const lineTime = (e: CalendarEvent, day: string) => (!e.all_day && firstDay(e) === day ? formatClock(clockOf(e.start)) : '');
  const open = (e: CalendarEvent) => {
    dayOpen = false;
    dialog = { event: e, day: selected };
  };
  const showCalendar = $derived(config.show_calendar !== false);
  const done = () => {
    dialog = null;
    feed.reload();
  };
</script>

{#snippet dayList(day: string)}
  {@const list = eventsOn(events, day)}
  {#if list.length === 0}
    <p class="meta">{host.t('calendar.month.empty_day')}</p>
  {:else}
    <ul class="list">
      {#each list as e (e.calendar_id + '|' + e.occ_key)}
        <li><EventRow event={e} time={timeText(e, host.t, formatClock, day)} now={$now} t={host.t} {showCalendar} onclick={() => open(e)} /></li>
      {/each}
    </ul>
  {/if}
{/snippet}

<div class="month" class:narrow>
  {#if $feed.status === 'failed' && !data}
    <p class="meta" role="status">{host.t('calendar.failed')}</p>
  {:else if $feed.status === 'denied'}
    <p class="meta" role="status">{host.t('calendar.no_calendars')}</p>
  {:else if data && current}
    <header>
      <h3>{monthTitle(current)}</h3>
      <div class="nav">
        <button type="button" class="secondary icon" aria-label={host.t('calendar.month.prev')} title={host.t('calendar.month.prev')} onclick={() => go(-1)}>
          <Icon path={mdiChevronLeft} size="1.2rem" />
        </button>
        <button type="button" class="secondary" onclick={goToday}>{host.t('calendar.month.today')}</button>
        <button type="button" class="secondary icon" aria-label={host.t('calendar.month.next')} title={host.t('calendar.month.next')} onclick={() => go(1)}>
          <Icon path={mdiChevronRight} size="1.2rem" />
        </button>
        {#if canAdd}
          <button type="button" class="secondary" aria-label={host.t('calendar.agenda.add_label')} onclick={() => (dialog = { event: null, day: selected })}>
            {host.t('calendar.agenda.add')}
          </button>
        {/if}
      </div>
    </header>
    {#if data.calendars.length === 0}
      <p class="meta" role="status">{host.t('calendar.no_calendars')}</p>
    {/if}
    <!-- Each day is a button whose label names the date and its number of events. -->
    <div class="grid" style:--weeks={weeks.length}>
      <div class="week head" aria-hidden="true">
        {#each weeks[0] as d (d)}
          <span class="wd">{weekdayName(d)}</span>
        {/each}
      </div>
      {#each weeks as week (week[0])}
        <div class="week">
          {#each week as day (day)}
            {@const list = eventsOn(events, day)}
            <div class="cell" class:other={day.slice(0, 7) !== current.slice(0, 7)} class:today={day === today} class:sel={narrow && day === selected} data-day={day}>
              <button
                type="button"
                class="pick"
                aria-label={dayLabel(day, list.length)}
                aria-current={day === today ? 'date' : undefined}
                aria-pressed={narrow ? day === selected : undefined}
                onclick={() => pick(day)}
              >
                <span class="top">
                  <span class="num">{Number(day.slice(8))}</span>
                  <!-- "+2 weitere" beside the date: the three lines keep their room. -->
                  {#if !narrow && list.length > LINES}<span class="more" aria-hidden="true">{host.t('calendar.month.more', { n: list.length - LINES })}</span>{/if}
                </span>
                {#if narrow}
                  <span class="dots" aria-hidden="true">
                    {#each list.slice(0, LINES) as e (e.calendar_id + '|' + e.occ_key)}
                      <span class="dot" style:background={colorOf(e.color, e.calendar_id)}></span>
                    {/each}
                    {#if list.length > LINES}<span class="plus">+</span>{/if}
                  </span>
                {:else}
                  <span class="lines" aria-hidden="true">
                    {#each list.slice(0, LINES) as e (e.calendar_id + '|' + e.occ_key)}
                      <span class="line" class:allday={e.all_day} style:--c={colorOf(e.color, e.calendar_id)} title={`${eventTitle(e, host.t)} · ${e.calendar_name}`}>
                        {#if lineTime(e, day)}<span class="lt">{lineTime(e, day)}</span>{/if}
                        {eventTitle(e, host.t)}
                      </span>
                    {/each}
                  </span>
                {/if}
              </button>
            </div>
          {/each}
        </div>
      {/each}
    </div>
    {#if narrow}
      <section class="daylist" aria-label={host.t('calendar.month.list', { date: longDay(selected) })}>
        <h4>{longDay(selected)}{selected === today ? ` · ${host.t('calendar.today')}` : ''}</h4>
        {@render dayList(selected)}
      </section>
    {/if}
  {:else}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {/if}
</div>

{#if dayOpen && !narrow && data}
  <Dialog title={host.t('calendar.month.list', { date: longDay(selected) })} oncancel={() => (dayOpen = false)} closable backdropCancel>
    {@render dayList(selected)}
  </Dialog>
{/if}

{#if dialog && data}
  <EventDialog event={dialog.event} calendars={own} day={dialog.day} onclose={() => (dialog = null)} onsaved={done} ondeleted={done} />
{/if}

<style>
  .month {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    overflow: auto;
  }
  .month > p {
    margin: 0;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  h3 {
    margin: 0;
    font-size: var(--font-size-m);
    flex: 1 1 auto;
  }
  .nav {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .nav button {
    padding: var(--space-1) var(--space-2);
    min-height: 2.25rem;
  }
  @media (pointer: coarse), (max-width: 40rem) {
    .nav button {
      min-height: 2.5rem;
    }
  }
  .icon {
    display: inline-flex;
    align-items: center;
  }
  /* The weeks share the tile's height, each at least 3.9rem (the tile scrolls below that). */
  .grid {
    flex: 1 1 0;
    min-height: calc(1.75rem + var(--weeks) * 3.9rem);
    display: grid;
    grid-template-rows: auto repeat(var(--weeks), minmax(3.9rem, 1fr));
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-m);
    overflow: hidden;
  }
  .narrow .grid {
    flex: none;
    min-height: 0;
    grid-template-rows: auto repeat(var(--weeks), 2.75rem);
  }
  .week {
    display: grid;
    grid-template-columns: repeat(7, minmax(0, 1fr));
  }
  .week + .week {
    border-top: 1px solid var(--color-border-subtle);
  }
  .wd {
    padding: var(--space-1);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    text-align: center;
  }
  .cell {
    display: flex;
    min-width: 0;
    min-height: 0;
  }
  .cell + .cell {
    border-inline-start: 1px solid var(--color-border-subtle);
  }
  .pick {
    flex: 1 1 auto;
    min-width: 0;
    margin: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 2px;
    padding: 2px var(--space-1);
    border: 0;
    border-radius: 0;
    background: none;
    color: var(--color-text);
    font: inherit;
    font-weight: 400;
    text-align: start;
    cursor: pointer;
    overflow: hidden;
  }
  .pick:hover {
    background: color-mix(in srgb, currentColor 5%, transparent);
  }
  .pick:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: -3px;
  }
  .other .pick {
    color: var(--color-text-muted);
    background: var(--color-surface-sunken);
  }
  .top {
    display: flex;
    align-items: baseline;
    gap: var(--space-1);
    min-width: 0;
  }
  .num {
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
    min-width: 1.6em;
    text-align: center;
    border-radius: 999px;
  }
  /* Today: filled number plus a bold weight (and "Heute" in its label), not colour alone. */
  .today .num {
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 700;
  }
  .sel .pick {
    box-shadow: inset 0 0 0 2px var(--color-accent);
  }
  .lines {
    display: grid;
    gap: 1px;
    min-width: 0;
  }
  .line {
    display: block;
    padding: 0 3px;
    border-inline-start: 3px solid var(--c);
    border-radius: 2px;
    font-size: 0.75rem;
    line-height: 1.35;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .line.allday {
    background: color-mix(in srgb, var(--c) 18%, transparent);
  }
  .lt {
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
    margin-inline-end: 3px;
  }
  .more {
    margin-inline-start: auto;
    font-size: 0.75rem;
    color: var(--color-text-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .narrow .pick {
    align-items: center;
  }
  .narrow .top {
    align-self: center;
  }
  .dots {
    display: flex;
    gap: 2px;
    align-items: center;
    min-height: 0.5rem;
  }
  .dots .dot {
    width: 0.4rem;
    height: 0.4rem;
  }
  .plus {
    font-size: 0.7rem;
    line-height: 1;
    color: var(--color-text-muted);
  }
  .daylist h4 {
    margin: var(--space-1) 0;
    font-size: var(--font-size-s);
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  .dot {
    flex: none;
    width: 0.65rem;
    height: 0.65rem;
    border-radius: 50%;
  }
</style>
