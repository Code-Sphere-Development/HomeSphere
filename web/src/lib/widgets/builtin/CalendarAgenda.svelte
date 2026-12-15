<script lang="ts">
  import { mdiWaterPercent } from '@mdi/js';
  import { onMount } from 'svelte';
  import { currentState } from '$lib/devices';
  import Icon from '$lib/components/Icon.svelte';
  import { formatNumber } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import { addDays } from '$lib/recur';
  import type { CalendarEvent } from '$lib/calendar/api';
  import { agendaGroups, clockFormatter, dayFormatter, dayHeading, timeText, writableCalendars } from '$lib/calendar/format';
  import { configIds, createCalendarFeed, now, widgetCalendars } from '$lib/calendar/store.svelte';
  import { filterEvents, followsSelection, hiddenCalendars } from '$lib/calendar/selection';
  import EventDialog from '$lib/components/calendar/EventDialog.svelte';
  import EventRow from '$lib/components/calendar/EventRow.svelte';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { pickWeather, weatherView } from '../home-data';
  import { fitRows } from '../fit-rows';
  import { weatherIcon } from '../weather-icons';

  /**
   * `calendar_agenda` (Termine): the events of the next days (config days,
   * 1–31, default 7) over the calendars of calendar_ids (none: all the
   * viewer sees), at most max_items (default 20). Grouped by day ("Heute",
   * "Morgen", "Mi., 26. Nov."), each with its time or "Ganztägig", title,
   * location and calendar (colour dot plus name, never colour alone);
   * running events say "jetzt". A click opens the event dialog; "+ Termin"
   * shows when the viewer may write to a calendar.
   * `show_calendar` (default true) shows or hides the calendar of each event.
   * Each event is one line (start time, calendar colour dot, title on one
   * line, location muted behind it or on a line of its own) and only whole lines show, with "+N
   * weitere" below; `detailed` brings back the old rows with location and
   * calendar on lines of their own.
   * `compact`: one tight line per event, at most `max_events` (default 3) in
   * all. `weather_capability_id`: a weather capability (weather contract)
   * whose daily forecast adds a symbol with high/low to each day's heading.
   */
  let { config, host }: WidgetProps = $props();

  const ids = $derived(configIds(config));
  const days = $derived(Number.isInteger(config.days) && (config.days as number) >= 1 ? Math.min(31, config.days as number) : 7);
  const compact = $derived(config.compact === true);
  const showCalendar = $derived(config.show_calendar !== false);
  const dense = $derived(config.detailed !== true);
  const count = (v: unknown, def: number, top: number) => (Number.isInteger(v) && (v as number) >= 1 ? Math.min(top, v as number) : def);
  const max = $derived(compact ? count(config.max_events, 3, 50) : count(config.max_items, 20, 100));

  // Weather per day (optional): the daily forecast of the configured weather capability.
  const wxId = $derived(typeof config.weather_capability_id === 'string' ? config.weather_capability_id : '');
  const wxSource = $derived(wxId ? pickWeather($deviceSource.devices, wxId) : null);
  const wxDaily = $derived(
    wxSource ? new Map(weatherView(wxSource.cap, currentState(wxSource.cap, $states.get(wxSource.cap.id)), host.locale, host.t).daily.map((d) => [d.date, d] as const)) : new Map()
  );
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(wxSource ? [wxSource.cap.id] : []));
  onMount(() => () => watcher.stop());
  const deg = (v: number | null) => (v === null ? '–' : `${formatNumber(Math.round(v))}°`);
  const feed = $derived.by(() => {
    const n = days;
    return createCalendarFeed((today) => ({ from: today, to: addDays(today, n) }), ids);
  });
  const data = $derived($feed.data);
  // follow_selection (Kalender dashboard): only the calendars chosen in the selection chip.
  const hidden = $derived(followsSelection(config) ? $hiddenCalendars : []);
  const groups = $derived(data ? agendaGroups(filterEvents(data.events, hidden), data.today, days, max) : []);
  /** The widget's own calendars: "+ Termin" and the dialog offer only these. */
  const total = $derived(groups.reduce((n, g) => n + g.items.length, 0));
  const own = $derived(data ? widgetCalendars(data.calendars, ids) : []);
  const canAdd = $derived(writableCalendars(own).length > 0);

  const formatDay = $derived(dayFormatter(host.locale, { weekday: 'short', day: 'numeric', month: 'short' }));
  const formatClock = $derived(clockFormatter(host.locale));

  /** The open dialog: an event, or null for a new one. */
  let dialog = $state<{ event: CalendarEvent | null } | null>(null);
  const done = () => {
    dialog = null;
    feed.reload();
  };
</script>

<div class="agenda" class:compact>
  {#if data && data.calendars.length > 0 && groups.length > 0}
    <h3>{host.t('calendar.agenda.title')} <span class="count">{host.t(total === 1 ? 'calendar.agenda.count_one' : 'calendar.agenda.count', { n: total })}</span></h3>
  {/if}
  <div class="list" use:fitRows={(n) => host.t('widgets.more_rows', { n })}>
  {#if $feed.status === 'failed'}
    <p class="meta" role="status">{host.t('calendar.failed')}</p>
  {:else if $feed.status === 'denied'}
    <p class="meta" role="status">{host.t('calendar.no_calendars')}</p>
  {:else if data}
    {#if data.calendars.length === 0}
      <p class="meta" role="status">{host.t('calendar.no_calendars')}</p>
    {:else if groups.length === 0}
      <p class="meta">{days === 1 ? host.t('calendar.agenda.empty_one') : host.t('calendar.agenda.empty', { n: days })}</p>
    {:else}
      {#each groups as g (g.day)}
        {@const wx = wxDaily.get(g.day)}
        <section class="day">
          <h4><span>{dayHeading(g.day, data.today, host.t, formatDay)}</span>{#if wx}<span class="wx" data-testid="day-weather"><Icon path={weatherIcon(wx.condition)} size="1.25em" label={host.t(`widgets.weather.conditions.${wx.condition}`)} /><span>{deg(wx.max)} / {deg(wx.min)}</span></span>{/if}</h4>
          <ul>
            {#each g.items as it (it.event.calendar_id + '|' + it.event.occ_key)}
              <li><EventRow event={it.event} time={timeText(it.event, host.t, formatClock, g.day)} now={$now} t={host.t} {compact} {dense} {showCalendar} onclick={() => (dialog = { event: it.event })} /></li>
            {/each}
          </ul>
        </section>
      {/each}
    {/if}
  {:else}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {/if}
  </div>
  {#if canAdd}
    <div class="foot">
      <button type="button" class="secondary" aria-label={host.t('calendar.agenda.add_label')} onclick={() => (dialog = { event: null })}>{host.t('calendar.agenda.add')}</button>
    </div>
  {/if}
</div>

{#if dialog && data}
  <EventDialog event={dialog.event} calendars={own} onclose={() => (dialog = null)} onsaved={done} ondeleted={done} />
{/if}

<style>
  .agenda {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    overflow: hidden;
  }
  .list {
    flex: 1 1 auto;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    /* spaced by the gap above */
    --more-rows-gap: 0px;
  }
  .list > p {
    margin: 0;
  }
  h3 {
    flex: none;
    margin: 0;
    font-size: var(--font-size-m);
  }
  .count {
    margin-inline-start: var(--space-1);
    font-weight: 400;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  h4 {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0 0 var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 600;
    color: var(--color-text-muted);
  }
  .wx {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    font-weight: 400;
    font-variant-numeric: tabular-nums;
    color: var(--color-text);
    white-space: nowrap;
  }
  .compact {
    gap: var(--space-1);
    padding: var(--space-2) var(--space-3);
  }
  .compact h4 {
    margin-bottom: 0;
  }
  .compact h3 {
    display: none;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  /* "+ Termin" stays below the list, which only shows whole rows. */
  .foot {
    flex: none;
  }
  @container tile (max-width: 8rem) {
    .wx span:last-child {
      display: none;
    }
    .agenda {
      padding: var(--space-2);
    }
    .foot {
      display: none;
    }
  }
  /* One row high: only the next appointment. */
  @container tile (max-height: 6.5rem) {
    .foot,
    .day ~ .day,
    .day li:nth-child(n + 2) {
      display: none;
    }
    .list {
      justify-content: center;
    }
  }
  /* Two rows: no title and no "+ Termin" button, the list is what counts. */
  @container tile (max-height: 11rem) {
    .foot,
    h3 {
      display: none;
    }
  }
</style>
