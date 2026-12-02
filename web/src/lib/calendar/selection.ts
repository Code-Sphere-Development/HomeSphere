import { writable, type Readable } from 'svelte/store';
import type { Calendar, CalendarEvent } from './api';

/**
 * The calendar selection of the Kalender dashboard: per viewer and browser
 * (localStorage), never part of the shared layout. Stored are the calendars
 * the viewer switched OFF, so that new calendars show by default and an
 * empty list means "all".
 */
export const SELECTION_KEY = 'homesphere.calendar.selection';

function browserStorage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

/** The stored hidden ids; anything unreadable or malformed means none (all shown). */
export function loadHidden(storage: Pick<Storage, 'getItem'> | null = browserStorage()): string[] {
  try {
    const raw = storage?.getItem(SELECTION_KEY);
    const v: unknown = raw ? JSON.parse(raw) : null;
    const list = v && typeof v === 'object' ? (v as { hidden?: unknown }).hidden : null;
    return Array.isArray(list) ? [...new Set(list.filter((x): x is string => typeof x === 'string' && x !== ''))] : [];
  } catch {
    return [];
  }
}

/** Stores the hidden ids (a failing storage is ignored: the choice then lasts until reload). */
export function saveHidden(hidden: string[], storage: Pick<Storage, 'setItem' | 'removeItem'> | null = browserStorage()): void {
  try {
    if (hidden.length === 0) storage?.removeItem(SELECTION_KEY);
    else storage?.setItem(SELECTION_KEY, JSON.stringify({ hidden }));
  } catch {
    // private window, blocked or full storage
  }
}

/**
 * The hidden ids after a click on calendar id among allIds. While every
 * calendar shows, a click chooses that one alone (the usual wish: "only
 * Gmail"); afterwards a click switches the calendar on or off. Switching
 * off the last one shown returns to all.
 */
export function toggleHidden(hidden: string[], id: string, allIds: string[]): string[] {
  const off = hidden.filter((h) => allIds.includes(h));
  if (off.length === 0) return allIds.filter((a) => a !== id);
  if (off.includes(id)) return off.filter((h) => h !== id);
  const next = [...off, id];
  return allIds.every((a) => next.includes(a)) ? [] : next;
}

/** Drops calendars that are gone; when none of the remaining ones would show, everything does. */
export function pruneHidden(hidden: string[], allIds: string[]): string[] {
  const off = hidden.filter((h) => allIds.includes(h));
  return allIds.length > 0 && allIds.every((a) => off.includes(a)) ? [] : off;
}

/** The events of the calendars that are not hidden. */
export function filterEvents(events: CalendarEvent[], hidden: string[]): CalendarEvent[] {
  return hidden.length === 0 ? events : events.filter((e) => !hidden.includes(e.calendar_id));
}

/** The calendars by name (then id): the order of the chips. */
export function sortedCalendars(calendars: Calendar[]): Calendar[] {
  return [...calendars].sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
}

interface HiddenStore extends Readable<string[]> {
  set(hidden: string[]): void;
  /** Reads the storage again (tests). */
  reload(): void;
}

function createHiddenStore(): HiddenStore {
  const { subscribe, set } = writable<string[]>(loadHidden());
  return {
    subscribe,
    set(hidden) {
      saveHidden(hidden);
      set(hidden);
    },
    reload: () => set(loadHidden())
  };
}

/** The hidden calendars, shared by the selection chip and the calendar widgets that follow it. */
export const hiddenCalendars = createHiddenStore();

/** Whether a calendar widget follows the selection (config follow_selection, set on the Kalender dashboard). */
export const followsSelection = (config: Record<string, unknown>): boolean => config.follow_selection === true;
