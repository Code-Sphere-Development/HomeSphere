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
    dense = false,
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
    /** The agenda's one-line row: start time (the end follows from 28rem width on, and is in the title), colour dot, title on one line, location muted behind it when it fits, else on a line of its own, cut with an ellipsis (hidden when very narrow, still read out). */
    dense?: boolean;
    /** Colour dot and calendar name (default true); false drops both, also from the accessible name. */
    showCalendar?: boolean;
    onclick: () => void;
  } = $props();

  const title = $derived(eventTitle(event, t));
  /** "15:30 – 16:15" shows as "15:30"; "Ganztägig", "ab 08:00", "bis 15:00" stay. */
  const short = $derived(time.split(' – ')[0]);
  const end = $derived(time.split(' – ')[1] ?? '');
  const hover = $derived([`${time} · ${title}`, event.location, showCalendar ? event.calendar_name : ''].filter(Boolean).join(' · '));
</script>

<!-- No aria-label: the content (time, "jetzt", title, location, calendar) is the name. -->
<div class="row">
{#if dense && !compact}
<button type="button" class="item dense" title={hover} {onclick}>
  <span class="time">
    <span class="t-short" aria-hidden="true" data-end={end || undefined}>{short}</span>
    <span class="sr">{time}</span>
  </span>
  {#if showCalendar}<span class="dot" style:background={colorOf(event.color, event.calendar_id)} aria-hidden="true"></span>{/if}
  <span class="body">
    {#if isRunning(event, now)}<span class="now">{t('calendar.now')}</span>{/if}
    <span class="title" class:private={event.private}>{title}</span>
    {#if event.location}<span class="loc">{event.location}</span>{/if}
    {#if showCalendar}<span class="calname sr">{event.calendar_name}</span>{/if}
  </span>
</button>
{:else}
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
{/if}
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
    .item:not(.compact):not(.dense) {
      flex-direction: column;
      gap: 2px;
    }
    .item:not(.compact):not(.dense) .time {
      width: auto;
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: var(--space-2);
    }
    .item:not(.compact):not(.dense) .body {
      width: 100%;
      flex: none;
    }
  }
  /* dense: the agenda's one-line row: time and title on one baseline; the location follows the title when it fits, else it takes a muted line of its own, cut with an ellipsis. */
  .dense {
    position: relative;
    align-items: baseline;
    gap: var(--space-2);
    padding-block: 2px;
    min-height: 1.75rem;
  }
  @media (pointer: coarse) {
    .dense {
      min-height: 2.75rem;
      align-items: center;
    }
  }
  .dense .time {
    display: block;
    min-width: 3.6rem;
    white-space: nowrap;
  }
  .dense .dot {
    align-self: flex-start;
    margin-top: calc((1lh - 0.65rem) / 2 + 2px);
  }
  .dense .body {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    column-gap: var(--space-2);
    row-gap: 0;
    overflow: hidden;
  }
  .dense .title {
    flex: 0 1 auto;
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dense .loc {
    flex: 0 1 auto;
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .dense .now {
    margin-inline-end: var(--space-1);
    padding: 0 var(--space-1);
    border-radius: var(--radius-s);
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  /* visually hidden, still read out */
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  @container evrow (min-width: 28rem) {
    .dense .t-short[data-end]::after {
      content: ' – ' attr(data-end);
    }
    .dense .time {
      min-width: 6.2rem;
    }
  }
  /* Very narrow: the time on a line of its own, dot and title below. */
  @container evrow (max-width: 14rem) {
    .dense {
      flex-wrap: wrap;
      row-gap: 0;
    }
    .dense .time {
      flex-basis: 100%;
      min-width: 0;
      font-size: var(--font-size-s);
    }
    .dense .body {
      flex: 1 1 0;
    }
  }
  @container evrow (max-width: 14rem) {
    .dense .loc {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  }
  .dot {
    flex: none;
    width: 0.65rem;
    height: 0.65rem;
    border-radius: 50%;
  }
</style>
