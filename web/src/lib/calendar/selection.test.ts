// @vitest-environment happy-dom
import { beforeEach, expect, test } from 'vitest';
import { get } from 'svelte/store';
import type { Calendar, CalendarEvent } from './api';
import { SELECTION_KEY, filterEvents, hiddenCalendars, loadHidden, pruneHidden, saveHidden, sortedCalendars, toggleHidden } from './selection';

const all = ['a', 'b', 'c'];

function ev(calendar_id: string): CalendarEvent {
  return { calendar_id } as CalendarEvent;
}

beforeEach(() => {
  localStorage.clear();
  hiddenCalendars.reload();
});

test('default: nothing hidden, so all calendars show', () => {
  expect(loadHidden()).toEqual([]);
  expect(get(hiddenCalendars)).toEqual([]);
});

test('the first click chooses one calendar alone, further clicks toggle', () => {
  let h = toggleHidden([], 'b', all);
  expect(h).toEqual(['a', 'c']);
  h = toggleHidden(h, 'a', all); // a on again
  expect(h).toEqual(['c']);
  h = toggleHidden(h, 'c', all); // c on again: all show
  expect(h).toEqual([]);
  h = toggleHidden(['a', 'c'], 'b', all); // the last one shown goes off: back to all
  expect(h).toEqual([]);
  h = toggleHidden(['c'], 'a', all);
  expect(h).toEqual(['c', 'a']);
});

test('"Alle" is the empty hidden list and is persisted', () => {
  hiddenCalendars.set(['a']);
  expect(localStorage.getItem(SELECTION_KEY)).toBe('{"hidden":["a"]}');
  hiddenCalendars.set([]);
  expect(localStorage.getItem(SELECTION_KEY)).toBeNull();
});

test('the choice survives a reload', () => {
  hiddenCalendars.set(['b', 'c']);
  hiddenCalendars.reload();
  expect(get(hiddenCalendars)).toEqual(['b', 'c']);
  expect(loadHidden()).toEqual(['b', 'c']);
});

test('vanished calendars are dropped, new ones show by default', () => {
  expect(pruneHidden(['a', 'gone'], ['a', 'b'])).toEqual(['a']);
  // A new calendar d is not in the hidden list: shown.
  expect(filterEvents([ev('d')], ['a', 'b'])).toHaveLength(1);
  // Nothing of the remaining ones would show: everything does.
  expect(pruneHidden(['a', 'b', 'gone'], ['a', 'b'])).toEqual([]);
});

test('broken or unavailable storage means all, writes never throw', () => {
  expect(loadHidden({ getItem: () => '{nope' })).toEqual([]);
  expect(loadHidden({ getItem: () => '{"hidden":"a"}' })).toEqual([]);
  expect(loadHidden({ getItem: () => '{"hidden":["a",3,"a",""]}' })).toEqual(['a']);
  expect(
    loadHidden({
      getItem: () => {
        throw new Error('blocked');
      }
    })
  ).toEqual([]);
  expect(() =>
    saveHidden(['a'], {
      setItem: () => {
        throw new Error('full');
      },
      removeItem: () => {}
    })
  ).not.toThrow();
});

test('chips sort by name', () => {
  const c = (id: string, name: string) => ({ id, name, color: '', level: 'view', writable: false }) as Calendar;
  expect(sortedCalendars([c('1', 'Gmail'), c('2', 'Arbeit'), c('3', 'Familie')]).map((x) => x.name)).toEqual(['Arbeit', 'Familie', 'Gmail']);
});

test('filterEvents keeps the calendars not hidden', () => {
  expect(filterEvents([ev('a'), ev('b')], ['a']).map((e) => e.calendar_id)).toEqual(['b']);
  expect(filterEvents([ev('a')], [])).toHaveLength(1);
});
