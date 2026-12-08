<script lang="ts">
  import type { CalendarEvent } from '$lib/calendar/api';
  import { colorOf, eventTitle, isRunning } from '$lib/calendar/format';

  /**
   * One event of the agenda or a day list, as a button: its time (or
   * "Ganztägig"), "jetzt" while it runs (as text), title ("Privater
   * Termin" for a masked one), location and calendar (colour dot plus
   * name, never colour alone; `showCalendar` false drops both); all of it
   * is the button's accessible name. The row adapts to its own width: below
   * 20rem the time (and "jetzt") sits on its own line above the body.
   */
  let {
    event,
    time,
    now,
    t,
    compact = false,
    showCalendar = true,
    onclick
  }: {
    event: CalendarEvent;
    /** The time as text (timeText). */
    time: string;
    /** The current instant (ms). */
    now: number;
    t: (key: string, params?: Record<string, string | number>) => string;
    /** One tight line: time and title, calendar as a dot (its name stays in the accessible name), no location. */
    compact?: boolean;
    /** Colour dot and calendar name (default true); false drops both, also from the accessible name. */
    showCalendar?: boolean;
    onclick: () => void;
  } = $props();

  const title = $derived(eventTitle(event, t));
</script>

<!-- No aria-label: the content (time, "jetzt", title, location, calendar) is the name. -->
<div class="row">
<button type="button" class="item" class:compact {onclick}>
  <span class="time">
    {time}
    {#if isRunning(event, now)}<span class="now">{t('calendar.now')}</span>{/if}
  </span>
  <span class="body">
    <span class="title" class:private={event.private}>{title}</span>
    {#if event.location}<span class="sub">{event.location}</span>{/if}
    {#if showCalendar}<span class="sub cal"><span class="dot" style:background={colorOf(event.color, event.calendar_id)} aria-hidden="true"></span><span class="calname">{event.calendar_name}</span></span>{/if}
  </span>
</button>
</div>

<style>
  /* Container of the row: the layout follows the row's width, not the viewport. */
  .row {
    container-type: inline-size;
    container-name: evrow;
    width: 100%;
  }
  .item {
    display: flex;
    align-items: flex-start;
    gap: var(--space-3);
    width: 100%;
    padding: var(--space-1);
    border: 0;
    border-bottom: 1px solid var(--color-border-subtle);
    border-radius: 0;
    background: none;
    color: var(--color-text);
    font: inherit;
    font-weight: 400;
    text-align: start;
    cursor: pointer;
  }
  .item:hover {
    background: color-mix(in srgb, currentColor 5%, transparent);
  }
  .item:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .time {
    flex: none;
    width: 6.5rem;
    display: grid;
    gap: 2px;
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
  }
  .now {
    justify-self: start;
    padding: 0 var(--space-1);
    border-radius: var(--radius-s);
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 600;
  }
  .body {
    flex: 1;
    min-width: 0;
    display: grid;
    gap: 2px;
  }
  .title {
    overflow-wrap: break-word;
  }
  .title.private {
    font-style: italic;
  }
  .sub {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    overflow-wrap: break-word;
  }
  .cal {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    min-width: 0;
    max-width: 100%;
  }
  /* A long single token (e-mail address as calendar name) is cut with an ellipsis, never split. */
  .calname {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* compact: tight line; what is dropped visually stays readable for screen readers */
  .compact {
    gap: var(--space-2);
    padding: 2px var(--space-1);
    align-items: center;
  }
  .compact .time {
    width: auto;
    min-width: 5.6rem;
    white-space: nowrap;
    font-size: var(--font-size-s);
  }
  .compact .body {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .compact .title {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .compact .sub:not(.cal),
  .compact .calname {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .compact {
    position: relative;
  }
  /* Narrow: time on its own line above the title, the body takes the full width. */
  @container evrow (max-width: 20rem) {
    .item:not(.compact) {
      flex-direction: column;
      gap: 2px;
    }
    .item:not(.compact) .time {
      width: auto;
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: var(--space-2);
    }
    .item:not(.compact) .body {
      width: 100%;
      flex: none;
    }
  }
  .dot {
    flex: none;
    width: 0.65rem;
    height: 0.65rem;
    border-radius: 50%;
  }
</style>
