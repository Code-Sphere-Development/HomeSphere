import { readable } from 'svelte/store';
import { localDate } from '../recur';
import { createFeed, onUserChange, type Feed, type FeedDeps, type PlatformDay } from '../tasks';
import { onAccessChanged, onCalendarsChanged, onReconnected } from '../ws';
import { loadCalendars, loadEvents, type Calendar, type CalendarEvent } from './api';

/** What a calendar widget shows: the visible calendars and the occurrences of its range. */
export interface CalendarData extends PlatformDay {
  calendars: Calendar[];
  events: CalendarEvent[];
  /** The range loaded: from (inclusive) to (exclusive). */
  from: string;
  to: string;
}

/** The range of days a widget loads, from today (the browser's local date). */
export type Range = (today: string) => { from: string; to: string };

/** The next local midnight after now, as an ISO time. */
export function nextMidnight(now: Date): string {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1).toISOString();
}

/**
 * Loads the visible calendars and the occurrences of range over
 * calendarIds (none: all visible ones). The answer carries today and the
 * next local midnight, so the feed reloads at the day change (spec §11).
 */
export async function loadCalendarData(range: Range, calendarIds: string[], now: () => Date = () => new Date()): Promise<CalendarData> {
  const at = now();
  const today = localDate(at);
  const { from, to } = range(today);
  const [calendars, events] = await Promise.all([loadCalendars(), loadEvents(from, to, calendarIds)]);
  return { calendars, events, from, to, today, next_day_at: nextMidnight(at) };
}

const calendarDeps: FeedDeps = {
  onChange(reload) {
    const offs = [onCalendarsChanged((ids) => reload(ids)), onAccessChanged(() => reload(null)), onReconnected(() => reload(null))];
    return () => offs.forEach((off) => off());
  },
  onSessionChange: onUserChange
};

/**
 * A data source of a calendar widget after the pattern of the task feeds:
 * loaded while subscribed, reloaded on calendars_changed naming one of
 * calendarIds (any, when none are chosen), on access changes, after a
 * reconnect and at local midnight; dropped when another user signs in.
 * The core answers with the viewer's own rights (private events masked).
 */
export function createCalendarFeed(range: Range, calendarIds: string[], deps: FeedDeps = calendarDeps, now?: () => Date): Feed<CalendarData> {
  const ids = [...calendarIds];
  return createFeed(
    () => loadCalendarData(range, ids, now),
    (changed) => ids.length === 0 || changed.some((id) => ids.includes(id)),
    deps
  );
}

/** The calendars the viewer may see (widget settings, dialogs), reloaded on every calendar change. */
export const calendarList = createFeed(loadCalendars, () => true, calendarDeps);

/** The current instant, ticking every 30 s while subscribed ("jetzt", next event). */
export const now = readable(Date.now(), (set) => {
  set(Date.now());
  const h = setInterval(() => set(Date.now()), 30000);
  return () => clearInterval(h);
});

/** The calendars of a widget among the visible ones: those of ids (none: all), e.g. for "+ Termin" and the dialog's choice. */
export function widgetCalendars(calendars: Calendar[], ids: string[]): Calendar[] {
  return ids.length === 0 ? calendars : calendars.filter((c) => ids.includes(c.id));
}

/** The calendar ids of a widget config (calendar_ids; none: all visible ones). */
export function configIds(config: Record<string, unknown>): string[] {
  return Array.isArray(config.calendar_ids) ? config.calendar_ids.filter((x): x is string => typeof x === 'string' && x !== '') : [];
}
