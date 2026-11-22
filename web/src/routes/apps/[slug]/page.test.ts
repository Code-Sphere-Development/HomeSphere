// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app } from '$lib/stores/app';
import Page from './+page.svelte';

const h = vi.hoisted(() => ({ slug: 'wiki', search: '' }));
vi.mock('$app/state', () => ({
  page: {
    params: {
      get slug() {
        return h.slug;
      }
    },
    get url() {
      return new URL('http://x/apps/' + h.slug + h.search);
    }
  }
}));

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const apps = [
  { id: 'a1', slug: 'wiki', name: 'Wiki', icon: '', open_mode: 'frame' as const, status: 'up' as const },
  { id: 'a2', slug: 'grafana', name: 'Grafana', icon: '', open_mode: 'tab' as const, status: 'down' as const }
];

let n = 0;
let fetchMock: ReturnType<typeof vi.fn>;
let open: ReturnType<typeof vi.fn>;
let child: { opener: unknown; location: { href: string }; close: ReturnType<typeof vi.fn> };

beforeEach(() => {
  locale.set('de');
  h.slug = 'wiki';
  h.search = '';
  n = 0;
  app.set({ me: null, navigation: null, plugins: [], apps });
  fetchMock = vi.fn(async (url: string) =>
    url.includes('/launch') ? json({ url: `https://wiki.example/t?ticket=${++n}` }) : json({}, 404)
  );
  vi.stubGlobal('fetch', fetchMock);
  child = { opener: 'parent', location: { href: '' }, close: vi.fn() };
  // As in the spec: noopener makes window.open return null.
  open = vi.fn((_u: string, _t: string, features?: string) => (features?.includes('noopener') ? null : child));
  vi.stubGlobal('open', open);
});

afterEach(() => {
  vi.unstubAllGlobals();
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
});

const bodies = () => fetchMock.mock.calls.map((c) => JSON.parse((c[1] as RequestInit).body as string));

test('frame mode: iframe with title and launch url; next is sanitised', async () => {
  h.search = '?next=//evil.example';
  render(Page);
  const f = (await screen.findByTitle('Wiki')) as HTMLIFrameElement;
  expect(f.getAttribute('src')).toBe('https://wiki.example/t?ticket=1');
  expect(f.getAttribute('allow')).toBe('clipboard-write; fullscreen');
  expect(f.hasAttribute('sandbox')).toBe(false);
  expect(bodies()).toEqual([{ next: '/' }]);
});

test('frame mode without next sends none; reload gets a fresh url', async () => {
  render(Page);
  await screen.findByTitle('Wiki');
  expect(bodies()).toEqual([{}]);
  await fireEvent.click(screen.getByRole('button', { name: 'Neu laden' }));
  await waitFor(() => expect(screen.getByTitle('Wiki').getAttribute('src')).toBe('https://wiki.example/t?ticket=2'));
});

test('"In neuem Tab öffnen" opens a window in the click, then sets a fresh url', async () => {
  render(Page);
  await screen.findByTitle('Wiki');
  await fireEvent.click(screen.getByRole('button', { name: 'In neuem Tab öffnen' }));
  expect(open).toHaveBeenCalledWith('', '_blank');
  await waitFor(() => expect(child.location.href).toBe('https://wiki.example/t?ticket=2'));
  expect(child.opener).toBeNull();
});

test('tab mode: no launch on load, the button opens', async () => {
  h.slug = 'grafana';
  render(Page);
  const btn = await screen.findByRole('button', { name: 'App öffnen' });
  expect(open).not.toHaveBeenCalled();
  expect(fetchMock).not.toHaveBeenCalled();
  await fireEvent.click(btn);
  await waitFor(() => expect(child.location.href).toBe('https://wiki.example/t?ticket=1'));
  expect(child.opener).toBeNull();
});

test('blocked window shows the hint and does not launch', async () => {
  open.mockReturnValue(null);
  h.slug = 'grafana';
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'App öffnen' }));
  expect(await screen.findByText(/blockiert/)).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
});

test('launch error closes the opened window', async () => {
  h.slug = 'grafana';
  fetchMock.mockImplementation(async () => json({ error: { code: 'x' } }, 500));
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'App öffnen' }));
  await waitFor(() => expect(child.close).toHaveBeenCalled());
  expect(child.location.href).toBe('');
});

test('refreshing the app list does not re-launch the frame', async () => {
  render(Page);
  await screen.findByTitle('Wiki');
  app.update((a) => ({ ...a, apps: a.apps.map((x) => ({ ...x, status: 'down' as const })) }));
  await new Promise((r) => setTimeout(r, 20));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(screen.getByTitle('Wiki').getAttribute('src')).toBe('https://wiki.example/t?ticket=1');
});

test('unknown slug and launch 404 show not found', async () => {
  h.slug = 'nope';
  const r = render(Page);
  expect(await screen.findByText('App nicht gefunden')).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
  r.unmount();
  h.slug = 'wiki';
  fetchMock.mockImplementation(async () => json({ error: { code: 'not_found' } }, 404));
  render(Page);
  expect(await screen.findByText('App nicht gefunden')).toBeTruthy();
});
