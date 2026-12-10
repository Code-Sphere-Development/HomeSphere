import { beforeEach, describe, expect, test, vi } from 'vitest';
import * as api from '$lib/api';
import { EditorEnv } from './env.svelte';

vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: vi.fn() }));
vi.mock('$lib/devices', async (orig) => ({ ...(await orig<typeof import('$lib/devices')>()), loadDevices: vi.fn(async () => []) }));
vi.mock('$lib/admin/types', async (orig) => ({
  ...(await orig<typeof import('$lib/admin/types')>()),
  listUsers: vi.fn(async () => []),
  listRoles: vi.fn(async () => [])
}));

const request = vi.mocked(api.request);
beforeEach(() => {
  request.mockReset();
});

describe('task lists and tasks of the editor', () => {
  test('task lists and tasks are sorted by name; the tasks of a list are loaded once', async () => {
    request.mockImplementation((async (_m: string, path: string) => {
      switch (path) {
        case '/admin/modes':
          return { modes: [] };
        case '/admin/persons':
          return { persons: [{ id: 'p2', name: 'ben' }, { id: 'p1', name: 'Anna' }] };
        case '/admin/tasks/lists':
          return { lists: [{ id: 'l10', name: 'Liste 10', level: 'edit' }, { id: 'l2', name: 'liste 2' }, { id: 'lb', name: 'Bad' }] };
        case '/admin/calendars/sources':
          return { sources: [{ calendars: [{ id: 'c2', name: 'familie' }] }, { calendars: [{ id: 'c1', name: 'Arbeit' }, { id: 'c3', name: 'Zuhause' }] }] };
        case '/admin/automations':
          return { automations: [{ id: 'a2', name: 'beta', enabled: true }, { id: 'a1', name: 'Alpha', enabled: false }] };
        case '/admin/areas':
          return {
            areas: [
              { id: 'a3', name: 'Bad', floor_id: 'f2' },
              { id: 'a1', name: 'Küche', floor_id: 'f1' },
              { id: 'a2', name: 'Arbeitszimmer', floor_id: 'f2' },
              { id: 'a4', name: 'Garten', floor_id: null }
            ],
            floors: [
              { id: 'f1', name: 'Erdgeschoss', level: 0 },
              { id: 'f2', name: 'Obergeschoss', level: 1 }
            ]
          };
        case '/admin/timers':
          return { timers: [{ id: 't2', name: 'wäsche' }, { id: 't1', name: 'Backen' }] };
        case '/tasks/lists/l2':
          return { list: {}, tasks: [{ id: 't2', title: 'Wäsche' }, { id: 't1', title: 'abwaschen' }] };
      }
      throw new Error(`unexpected ${path}`);
    }) as typeof api.request);
    const env = new EditorEnv();
    await env.load();
    expect(env.loaded.taskLists).toBe(true);
    expect(env.persons.map((p) => p.name)).toEqual(['Anna', 'ben']);
    expect(env.taskLists).toEqual([
      { id: 'lb', name: 'Bad' },
      { id: 'l2', name: 'liste 2' },
      { id: 'l10', name: 'Liste 10' }
    ]);
    await env.loadTasks('l2');
    await env.loadTasks('l2');
    expect(env.tasks.l2).toEqual([
      { id: 't1', title: 'abwaschen' },
      { id: 't2', title: 'Wäsche' }
    ]);
    expect(request.mock.calls.filter((c) => c[1] === '/tasks/lists/l2')).toHaveLength(1);
    // Calendars of all sources, by name.
    expect(env.loaded.calendars).toBe(true);
    expect(env.calendars.map((c) => c.name)).toEqual(['Arbeit', 'familie', 'Zuhause']);
    expect(env.refs.calendar!('c2')).toBe('familie');
    expect(env.refs.taskList!('l2')).toBe('liste 2');
    // Rules by name (what the switching action can name).
    expect(env.loaded.automations).toBe(true);
    expect(env.automations).toEqual([
      { id: 'a1', name: 'Alpha' },
      { id: 'a2', name: 'beta' }
    ]);
    expect(env.refs.automation!('a2')).toBe('beta');
    // Rooms by floor, then by name; a room without a floor comes last.
    expect(env.loaded.areas).toBe(true);
    expect(env.areas.map((a) => a.label)).toEqual(['Erdgeschoss · Küche', 'Obergeschoss · Arbeitszimmer', 'Obergeschoss · Bad', 'Garten']);
    expect(env.refs.area!('a1')).toBe('Erdgeschoss · Küche');
    // Timers by name.
    expect(env.loaded.timers).toBe(true);
    expect(env.timers).toEqual([
      { id: 't1', name: 'Backen' },
      { id: 't2', name: 'wäsche' }
    ]);
    expect(env.refs.timer!('t1')).toBe('Backen');
    expect(env.refs.task!('t2')).toBe('Wäsche');
  });

  test('task lists that fail to load are marked so; a failing task request leaves the list empty', async () => {
    request.mockImplementation((async (_m: string, path: string) => {
      if (path === '/admin/modes') return { modes: [] };
      if (path === '/admin/persons') return { persons: [] };
      throw new Error('down');
    }) as typeof api.request);
    const env = new EditorEnv();
    await expect(env.load()).rejects.toThrow('down');
    expect(env.loaded.taskLists).toBe(false);
    expect(env.loaded.modes).toBe(true);
    await env.loadTasks('l1');
    expect(env.tasks.l1).toEqual([]);
  });
});
