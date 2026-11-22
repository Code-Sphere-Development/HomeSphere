import { afterEach, expect, test, vi } from 'vitest';
import { ApiError } from './api';
import { appInvalidField, followJob, getSupervisor, launchApp, listApps, removeInstalled, safeNext } from './apps';

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

afterEach(() => vi.unstubAllGlobals());

test.each([
  ['/', '/'],
  ['/a/b?x=1#h', '/a/b?x=1#h'],
  ['', '/'],
  ['abc', '/'],
  ['https://evil.example/', '/'],
  ['//evil.example', '/'],
  ['/\\evil.example', '/'],
  ['/a\nb', '/'],
  ['/a\tb', '/'],
  ['/a\x00b', '/'],
  ['/a\x7fb', '/'],
  ['/a\x1fb', '/'],
  ['/a b', '/a b'],
  ['/ä', '/ä']
])('safeNext(%j) = %j', (input, want) => {
  expect(safeNext(input)).toBe(want);
});

test('listApps returns the apps in API order, null as empty', async () => {
  const apps = [
    { id: 'b', slug: 'b', name: 'B', icon: '', open_mode: 'tab', status: 'down' },
    { id: 'a', slug: 'a', name: 'A', icon: 'mdi:home', open_mode: 'frame', status: 'up' }
  ];
  const f = vi.fn(async () => json({ apps }));
  vi.stubGlobal('fetch', f);
  expect(await listApps()).toEqual(apps);
  expect(f).toHaveBeenCalledWith('/api/v1/apps', expect.objectContaining({ method: 'GET' }));
  vi.stubGlobal('fetch', vi.fn(async () => json({ apps: null })));
  expect(await listApps()).toEqual([]);
});

test('launchApp posts next (only if given) and returns the url', async () => {
  const f = vi.fn(async () => json({ url: 'https://app.example/t?ticket=x' }));
  vi.stubGlobal('fetch', f);
  expect(await launchApp('a/1', '/x')).toBe('https://app.example/t?ticket=x');
  const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit];
  expect(url).toBe('/api/v1/apps/a%2F1/launch');
  expect(init.method).toBe('POST');
  expect(JSON.parse(init.body as string)).toEqual({ next: '/x' });
  await launchApp('a');
  expect(JSON.parse((f.mock.calls[1] as unknown as [string, RequestInit])[1].body as string)).toEqual({});
});

const err = (status: number, code: string, message = code) => json({ error: { code, message } }, status);

test.each([
  ['invalid: upstream_url', 'upstream_url'],
  ['invalid: port', 'port'],
  ['invalid: hostname', 'hostname'],
  ['invalid', null],
  ['invalid: something_else', null]
])('appInvalidField(%j) = %j', (message, want) => {
  expect(appInvalidField(new ApiError('invalid_input', 400, message))).toBe(want);
});

test('appInvalidField ignores other errors', () => {
  expect(appInvalidField(new ApiError('conflict', 409, 'invalid: port'))).toBeNull();
  expect(appInvalidField(new Error('x'))).toBeNull();
});

test('getSupervisor is null on 503 supervisor_unavailable, other errors throw', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => err(503, 'supervisor_unavailable')));
  expect(await getSupervisor()).toBeNull();
  vi.stubGlobal('fetch', vi.fn(async () => err(502, 'supervisor_error')));
  await expect(getSupervisor()).rejects.toMatchObject({ code: 'supervisor_error' });
});

test('removeInstalled returns the job id, or null for an orphan', async () => {
  const f = vi.fn(async (..._args: unknown[]) => json({ job_id: 'j1' }, 202));
  vi.stubGlobal('fetch', f);
  expect(await removeInstalled('grafana', true)).toBe('j1');
  expect(f.mock.calls[0][0]).toBe('/api/v1/admin/supervisor/apps/grafana?delete_data=true');
  vi.stubGlobal('fetch', vi.fn(async () => json({ removed: true })));
  expect(await removeInstalled('grafana', false)).toBeNull();
});

test('followJob polls until the job is no longer running', async () => {
  const states = [{ state: 'running', step: 'a' }, { state: 'running', step: 'b' }, { state: 'done' }];
  let i = 0;
  vi.stubGlobal('fetch', vi.fn(async () => json({ id: 'j', ...states[i++] })));
  const steps: (string | undefined)[] = [];
  const j = await followJob('j', (u) => steps.push(u.step), 1);
  expect(j?.state).toBe('done');
  expect(i).toBe(3);
  expect(steps).toEqual(['a', 'b', undefined]);
});

test('followJob stops without another poll or callback once aborted', async () => {
  const f = vi.fn(async (..._a: unknown[]) => json({ id: 'j', state: 'running', step: 's' }));
  vi.stubGlobal('fetch', f);
  const ctl = new AbortController();
  const seen: unknown[] = [];
  const p = followJob('j', (u) => { seen.push(u); ctl.abort(); }, 1, ctl.signal);
  expect(await p).toBeNull();
  expect(seen).toHaveLength(1);
  expect(f).toHaveBeenCalledTimes(1);
});
