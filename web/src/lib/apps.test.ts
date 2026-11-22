import { afterEach, expect, test, vi } from 'vitest';
import { launchApp, listApps, safeNext } from './apps';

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
