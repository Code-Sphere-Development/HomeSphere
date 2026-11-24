import { addDays, weekdayOffset } from '../recur';
import type { Calendar, CalendarEvent } from './api';

/*
 * Display helpers of the calendar widgets. Event times come from the core
 * in the platform zone ("2026-11-25T14:00:00+01:00"): days and clock times
 * are read from the string itself (its wall time), never converted into the
 * browser's zone. Only "läuft gerade" compares instants.
 */

type Tr = (key: string, params?: Record<string, string | number>) => string;

/** The day (YYYY-MM-DD) of a date or an RFC 3339 time. */
export const dayOf = (v: string): string => v.slice(0, 10);

/** The wall clock time HH:MM of an RFC 3339 time ("" for a date). */
export const clockOf = (v: string): string => (v.length >= 16 ? v.slice(11, 16) : '');

/** The first day the event covers. */
export const firstDay = (e: CalendarEvent): string => dayOf(e.start);

/**
 * The last day the event covers: the (inclusive) end of an all-day event;
 * for a timed one the day of its end, the day before when it ends exactly
 * at midnight (22:00–00:00 belongs to one day only).
 */
export function lastDay(e: CalendarEvent): string {
  const first = firstDay(e);
  const end = dayOf(e.end);
  if (e.all_day) return end < first ? first : end;
  if (end > first && clockOf(e.end) === '00:00') return addDays(end, -1);
  return end < first ? first : end;
}

/** Whether the event covers day. */
export const covers = (e: CalendarEvent, day: string): boolean => firstDay(e) <= day && day <= lastDay(e);

/** Whether a timed event runs at the instant now (ms); all-day events never say "jetzt". */
export function isRunning(e: CalendarEvent, now: number): boolean {
  if (e.all_day) return false;
  const s = Date.parse(e.start);
  const end = Date.parse(e.end);
  return s <= now && now < end;
}

/** The title to show: "Privater Termin" for a masked event, never its (empty) title. */
export function eventTitle(e: CalendarEvent, t: Tr): string {
  if (e.private) return t('calendar.private');
  return e.title.trim() || t('calendar.untitled');
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Names compared naturally and case-insensitively ("Kalender 2" before "Kalender 10"). */
export const compareNames = (a: string, b: string): number => collator.compare(a, b);

/** Calendars by name (then id), the order of every calendar picker. */
export function byName<T extends Pick<Calendar, 'id' | 'name'>>(cals: T[]): T[] {
  return [...cals].sort((a, b) => compareNames(a.name, b.name) || a.id.localeCompare(b.id));
}

/** The calendars a new event may go to: writable and level edit, by name. */
export const writableCalendars = (cals: Calendar[]): Calendar[] => byName(cals.filter((c) => c.writable && c.level === 'edit'));

/**
 * The order of events on one day, as the core sorts them: all-day first,
 * then by start, title and calendar name.
 */
export function compareEvents(a: CalendarEvent, b: CalendarEvent): number {
  if (a.all_day !== b.all_day) return a.all_day ? -1 : 1;
  const sa = a.all_day ? a.start : String(Date.parse(a.start)).padStart(16, '0');
  const sb = b.all_day ? b.start : String(Date.parse(b.start)).padStart(16, '0');
  if (sa !== sb) return sa < sb ? -1 : 1;
  return compareNames(a.title, b.title) || compareNames(a.calendar_name, b.calendar_name) || a.occ_key.localeCompare(b.occ_key);
}

/** The events covering day, in the order of compareEvents. */
export const eventsOn = (events: CalendarEvent[], day: string): CalendarEvent[] => events.filter((e) => covers(e, day)).sort(compareEvents);

export interface AgendaItem {
  event: CalendarEvent;
  /** The event began on an earlier day (it is listed once, on the first day shown). */
  continued: boolean;
}

export interface AgendaGroup {
  day: string;
  items: AgendaItem[];
}

/**
 * The agenda: every event once, on the first day of [today, today+days)
 * it covers, grouped by day in date order and sorted within a day (all-day
 * first, then by start, title, calendar name), at most max items in all.
 */
export function agendaGroups(events: CalendarEvent[], today: string, days: number, max: number): AgendaGroup[] {
  const end = addDays(today, days);
  const placed: { day: string; item: AgendaItem }[] = [];
  for (const e of events) {
    const first = firstDay(e);
    const day = first < today ? today : first;
    if (day >= end || lastDay(e) < day) continue;
    placed.push({ day, item: { event: e, continued: first < day } });
  }
  placed.sort((a, b) => (a.day !== b.day ? (a.day < b.day ? -1 : 1) : compareEvents(a.item.event, b.item.event)));
  const groups: AgendaGroup[] = [];
  for (const p of placed.slice(0, Math.max(0, max))) {
    const g = groups[groups.length - 1];
    if (g && g.day === p.day) g.items.push(p.item);
    else groups.push({ day: p.day, items: [p.item] });
  }
  return groups;
}

/** The first day (YYYY-MM-01) of the month of day. */
export const monthOf = (day: string): string => `${day.slice(0, 7)}-01`;

/** The first day of the month n months after month (a YYYY-MM-01). */
export function addMonths(month: string, n: number): string {
  const [y, m] = month.split('-').map(Number);
  const k = y * 12 + (m - 1) + n;
  return `${String(Math.floor(k / 12)).padStart(4, '0')}-${String((k % 12) + 1).padStart(2, '0')}-01`;
}

/**
 * The weeks of the month grid: Monday to Sunday, from the week of the 1st
 * to the week of the last day (days of the neighbouring months included).
 */
export function monthGrid(month: string): string[][] {
  const first = monthOf(month);
  const last = addDays(addMonths(first, 1), -1);
  let day = addDays(first, -weekdayOffset(first));
  const weeks: string[][] = [];
  while (day <= last) {
    const week: string[] = [];
    for (let i = 0; i < 7; i++) {
      week.push(day);
      day = addDays(day, 1);
    }
    weeks.push(week);
  }
  return weeks;
}

/** The time of an event as text: "Ganztägig", "14:00 – 15:00", or for one from an earlier day "bis 15:00". */
export function timeText(e: CalendarEvent, t: Tr, formatClock: (hhmm: string) => string, day?: string): string {
  if (e.all_day) return t('calendar.all_day');
  const startDay = firstDay(e);
  const endDay = lastDay(e);
  const start = formatClock(clockOf(e.start));
  const end = formatClock(clockOf(e.end));
  if (day && startDay < day) return day < endDay ? t('calendar.all_day') : t('calendar.until', { time: end });
  if (endDay > startDay) return t('calendar.from', { time: start });
  return `${start} – ${end}`;
}

/** A Intl formatter for HH:MM wall times in the locale (24 h in German, 12 h in English). */
export function clockFormatter(locale: string): (hhmm: string) => string {
  const f = new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit', timeZone: 'UTC' });
  return (hhmm) => {
    if (!hhmm) return '';
    const [h, m] = hhmm.split(':').map(Number);
    return f.format(new Date(Date.UTC(2000, 0, 1, h, m)));
  };
}

/** The day heading of the agenda: "Heute", "Morgen", else "Mi., 26. Nov.". */
export function dayHeading(day: string, today: string, t: Tr, formatDay: (d: string) => string): string {
  if (day === today) return t('calendar.today');
  if (day === addDays(today, 1)) return t('calendar.tomorrow');
  return formatDay(day);
}

/** A formatter of YYYY-MM-DD dates (no time zone shift). */
export function dayFormatter(locale: string, opts: Intl.DateTimeFormatOptions): (d: string) => string {
  const f = new Intl.DateTimeFormat(locale, { ...opts, timeZone: 'UTC' });
  return (d) => f.format(new Date(`${d}T00:00:00Z`));
}

/** Calendar colour, or a fixed one from a small palette by id when the calendar has none. */
export function colorOf(color: string, id: string): string {
  if (/^#[0-9a-fA-F]{6}$/.test(color)) return color;
  const palette = ['#1e88e5', '#43a047', '#e53935', '#8e24aa', '#fb8c00', '#00897b', '#6d4c41', '#3949ab'];
  let h = 0;
  for (const ch of id) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return palette[h % palette.length];
}

/**
 * The next event to point at today (info chip): a running or later timed
 * event of today first, else an all-day event of today; null: "Heute frei".
 */
export function nextToday(events: CalendarEvent[], today: string, now: number): CalendarEvent | null {
  const timed = events
    .filter((e) => !e.all_day && covers(e, today) && Date.parse(e.end) > now)
    .sort((a, b) => Date.parse(a.start) - Date.parse(b.start) || compareEvents(a, b));
  if (timed.length > 0) return timed[0];
  return events.filter((e) => e.all_day && covers(e, today)).sort(compareEvents)[0] ?? null;
}
