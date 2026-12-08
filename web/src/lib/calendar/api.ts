import { request } from '../api';

/** A level on a calendar, ascending (spec §8). */
export type CalendarLevel = 'view' | 'edit';

/** calendarView of internal/api/calendar_handlers.go. */
export interface Calendar {
  id: string;
  name: string;
  /** "#rrggbb" or "" (the client picks a colour then). */
  color: string;
  /** The viewer's own level. */
  level: CalendarLevel;
  /** A CalDAV calendar that takes changes (subscriptions and read-only calendars do not). */
  writable: boolean;
  /** The account (calendar source) and its display name; absent/empty for older answers. */
  source_id?: string;
  source_name?: string;
}

/**
 * occurrenceView: one occurrence of an event. An all-day one has start and
 * end as YYYY-MM-DD with end the LAST day (inclusive); a timed one has
 * RFC 3339 times in the platform zone. A private event the viewer may not
 * read has private true and empty title, location and description (the
 * client shows "Privater Termin").
 */
export interface CalendarEvent {
  calendar_id: string;
  calendar_name: string;
  color: string;
  uid: string;
  occ_key: string;
  start: string;
  end: string;
  all_day: boolean;
  title: string;
  location: string;
  description: string;
  recurring: boolean;
  private: boolean;
  /** One-off, writable calendar and level edit: may be changed and deleted here. */
  editable: boolean;
}

/**
 * What an event is created or changed with: start and end as YYYY-MM-DD
 * for an all-day event (end inclusive), else as local time
 * YYYY-MM-DDTHH:MM:SS of the platform zone.
 */
export interface EventInput {
  title: string;
  location: string;
  description: string;
  all_day: boolean;
  start: string;
  end: string;
}

const enc = encodeURIComponent;

/**
 * A path segment escaped exactly as Go escapes paths: $&+,:;=@ stay as
 * they are (as in "<ulid>@homesphere"), !'()* are escaped. The core's
 * router hands a segment escaped any other way to the handler still
 * escaped (and the event would not be found). A "/" in a UID goes as
 * %2F (the core decodes the segment itself).
 */
export function encSegment(s: string): string {
  return encodeURIComponent(s)
    .replace(/%(24|26|2B|2C|3A|3B|3D|40)/gi, (m) => decodeURIComponent(m))
    .replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
}

/** GET /calendars: the calendars the viewer may see, by name. */
export async function loadCalendars(): Promise<Calendar[]> {
  return (await request<{ calendars: Calendar[] }>('GET', '/calendars')).calendars;
}

/** GET /calendars/events: occurrences from (inclusive) to (exclusive, at most 92 days later) over calendarIds (none: all visible ones). */
export async function loadEvents(from: string, to: string, calendarIds: string[] = []): Promise<CalendarEvent[]> {
  const q = new URLSearchParams({ from, to });
  if (calendarIds.length > 0) q.set('calendars', calendarIds.join(','));
  return (await request<{ events: CalendarEvent[] }>('GET', `/calendars/events?${q}`)).events;
}

/** Creates a one-off event (level edit, writable calendar). */
export async function createEvent(calendarId: string, input: EventInput): Promise<{ calendar_id: string; uid: string }> {
  return request('POST', `/calendars/${enc(calendarId)}/events`, input);
}

/** Changes a one-off event; 409 calendar_conflict when it changed on the server meanwhile. */
export async function updateEvent(calendarId: string, uid: string, patch: Partial<EventInput>): Promise<void> {
  await request('PATCH', `/calendars/${enc(calendarId)}/events/${encSegment(uid)}`, patch);
}

export async function deleteEvent(calendarId: string, uid: string): Promise<void> {
  await request('DELETE', `/calendars/${enc(calendarId)}/events/${encSegment(uid)}`);
}
