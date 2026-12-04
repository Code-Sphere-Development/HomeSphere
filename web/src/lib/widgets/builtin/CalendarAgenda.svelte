<script lang="ts">
  import { addDays } from '$lib/recur';
  import type { CalendarEvent } from '$lib/calendar/api';
  import { agendaGroups, clockFormatter, dayFormatter, dayHeading, timeText, writableCalendars } from '$lib/calendar/format';
  import { configIds, createCalendarFeed, now, widgetCalendars } from '$lib/calendar/store.svelte';
  import { filterEvents, followsSelection, hiddenCalendars } from '$lib/calendar/selection';
  import EventDialog from '$lib/components/calendar/EventDialog.svelte';
  import EventRow from '$lib/components/calendar/EventRow.svelte';
  import type { WidgetProps } from '../contract';

  /**
   * `calendar_agenda` (Termine): the events of the next days (config days,
   * 1–30, default 7) over the calendars of calendar_ids (none: all the
   * viewer sees), at most max_items (default 20). Grouped by day ("Heute",
   * "Morgen", "Mi., 26. Nov."), each with its time or "Ganztägig", title,
   * location and calendar (colour dot plus name, never colour alone);
   * running events say "jetzt". A click opens the event dialog; "+ Termin"
   * shows when the viewer may write to a calendar.
   */
  let { config, host }: WidgetProps = $props();

  const ids = $derived(configIds(config));
  const days = $derived(Number.isInteger(config.days) && (config.days as number) >= 1 ? Math.min(30, config.days as number) : 7);
  const max = $derived(Number.isInteger(config.max_items) && (config.max_items as number) >= 1 ? (config.max_items as number) : 20);
  const feed = $derived.by(() => {
    const n = days;
    return createCalendarFeed((today) => ({ from: today, to: addDays(today, n) }), ids);
  });
  const data = $derived($feed.data);
  // follow_selection (Kalender dashboard): only the calendars chosen in the selection chip.
  const hidden = $derived(followsSelection(config) ? $hiddenCalendars : []);
  const groups = $derived(data ? agendaGroups(filterEvents(data.events, hidden), data.today, days, max) : []);
  /** The widget's own calendars: "+ Termin" and the dialog offer only these. */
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

<div class="agenda">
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
        <section class="day">
          <h4>{dayHeading(g.day, data.today, host.t, formatDay)}</h4>
          <ul>
            {#each g.items as it (it.event.calendar_id + '|' + it.event.occ_key)}
              <li><EventRow event={it.event} time={timeText(it.event, host.t, formatClock, g.day)} now={$now} t={host.t} onclick={() => (dialog = { event: it.event })} /></li>
            {/each}
          </ul>
        </section>
      {/each}
    {/if}
    {#if canAdd}
      <div class="foot">
        <button type="button" class="secondary" aria-label={host.t('calendar.agenda.add_label')} onclick={() => (dialog = { event: null })}>{host.t('calendar.agenda.add')}</button>
      </div>
    {/if}
  {:else}
    <p class="meta" role="status">{host.t('common.loading')}</p>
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
    overflow: auto;
  }
  .agenda > p {
    margin: 0;
  }
  h4 {
    margin: 0 0 var(--space-1);
    font-size: var(--font-size-s);
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--color-text-muted);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  .foot {
    margin-top: auto;
    padding-top: var(--space-1);
  }
  @container tile (max-width: 8rem) {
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
    .agenda {
      justify-content: center;
      overflow: hidden;
    }
  }
  /* Two rows: no "+ Termin" button, the list is what counts. */
  @container tile (max-height: 11rem) {
    .foot {
      display: none;
    }
  }
</style>
