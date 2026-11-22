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

function setActivation(active: boolean) {
  Object.defineProperty(navigator, 'userActivation', { value: { isActive: active }, configurable: true });
}

let n = 0;
let fetchMock: ReturnType<typeof vi.fn>;
let open: ReturnType<typeof vi.fn>;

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
  open = vi.fn(() => ({}));
  vi.stubGlobal('open', open);
  setActivation(false);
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

test('"In neuem Tab öffnen" launches anew and opens noopener', async () => {
  render(Page);
  await screen.findByTitle('Wiki');
  await fireEvent.click(screen.getByRole('button', { name: 'In neuem Tab öffnen' }));
  await waitFor(() => expect(open).toHaveBeenCalledWith('https://wiki.example/t?ticket=2', '_blank', 'noopener'));
});

test('tab mode: no auto-open without a click, button opens', async () => {
  h.slug = 'grafana';
  render(Page);
  const btn = await screen.findByRole('button', { name: 'App öffnen' });
  expect(open).not.toHaveBeenCalled();
  expect(fetchMock).not.toHaveBeenCalled();
  await fireEvent.click(btn);
  await waitFor(() => expect(open).toHaveBeenCalledWith('https://wiki.example/t?ticket=1', '_blank', 'noopener'));
});

test('tab mode: auto-opens after a click, hint when blocked', async () => {
  setActivation(true);
  open.mockReturnValue(null);
  h.slug = 'grafana';
  render(Page);
  await screen.findByText(/blockiert/);
  expect(open).toHaveBeenCalledTimes(1);
  expect(screen.getByRole('button', { name: 'App öffnen' })).toBeTruthy();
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
