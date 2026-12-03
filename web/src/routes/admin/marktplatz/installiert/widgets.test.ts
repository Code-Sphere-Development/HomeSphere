// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const pkg = (id: string, installedAt: string, extra: Record<string, unknown> = {}) => ({
  id,
  type: `x-${id}`,
  version: '1.0.0',
  title: { de: id, en: id },
  binding: 'none',
  bytes: 100,
  installed_by: 'admin',
  installed_at: installedAt,
  origin: 'upload',
  market_source: '',
  ...extra
});

type Call = { method: string; url: string; body: unknown };

/** Fetch stub: the widget list is mutable, `on` answers the rest by call. */
function stub(list: () => unknown[], on: (c: Call) => Response | Promise<Response> | undefined = () => undefined) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const c = { method: init?.method ?? 'GET', url, body: init?.body && typeof init.body === 'string' ? JSON.parse(init.body) : undefined };
      calls.push(c);
      if (c.method === 'GET' && url.endsWith('/admin/plugins')) return new Response(JSON.stringify({ plugins: [] }), { status: 200 });
      if (c.method === 'GET' && url.endsWith('/admin/widgets')) return new Response(JSON.stringify({ widgets: list() }), { status: 200 });
      return (await on(c)) ?? new Response('{}', { status: 200 });
    })
  );
  return calls;
}

// happy-dom does not resolve :checked, which Svelte's select binding reads.
const choose = async (select: HTMLElement, value: string) => {
  const s = select as HTMLSelectElement;
  const orig = s.querySelector.bind(s);
  s.querySelector = ((q: string) => (q === ':checked' ? [...s.options].find((o) => o.value === value) : orig(q))) as typeof s.querySelector;
  await fireEvent.change(s, { target: { value } });
};

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('widget packages are listed beside plugins; "updated" sorts by time, not by the formatted date text', async () => {
  stub(() => [pkg('zeta1', '2026-01-10T09:00:00Z'), pkg('omega1', '2025-12-20T09:00:00Z')]);
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('zeta1')).toBeTruthy());
  const names = () => [...container.querySelectorAll('tbody tr')].map((r) => ['zeta1', 'omega1'].find((n) => r.textContent?.includes(n)));
  await fireEvent.click(screen.getByRole('button', { name: /Aktualisiert/ }));
  expect(names()).toEqual(['omega1', 'zeta1']);
  await fireEvent.click(screen.getByRole('button', { name: /Aktualisiert/ }));
  expect(names()).toEqual(['zeta1', 'omega1']);
});

test('install a widget package from GitHub (kind chosen in the dialog), see an update, install it', async () => {
  const gh = { repo: 'acme/weather', tag: 'v1.0.0', latest_tag: 'v1.1.0', latest_version: '1.1.0', checked_at: null, last_error: '', update_available: true };
  let list: unknown[] = [];
  const calls = stub(
    () => list,
    (c) => {
      if (c.url.endsWith('/admin/widgets/github')) {
        list = [pkg('weather', '2026-01-10T09:00:00Z', { origin: 'github', github: gh })];
        return new Response(JSON.stringify(list[0]), { status: 200 });
      }
      if (c.url.endsWith('/github/update')) return new Response(JSON.stringify({ ...pkg('weather', '2026-01-10T09:00:00Z'), version: '1.1.0' }), { status: 200 });
    }
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Von GitHub installieren' }));
  const dialog = await screen.findByRole('dialog');
  await choose(within(dialog).getByRole('combobox', { name: 'Art des Pakets' }), 'widget');
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'GitHub-Repository' }), { target: { value: ' acme/weather ' } });
  await fireEvent.click(within(dialog).getByRole('checkbox'));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Installieren' }));
  await waitFor(() => expect(screen.getByText('Nicht geprüft · acme/weather')).toBeTruthy());
  expect(calls.find((c) => c.url.endsWith('/admin/widgets/github'))!.body).toEqual({ repo: 'acme/weather', replace: false });
  expect(screen.getByText('1.0.0 → 1.1.0')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: /^Aktualisieren auf 1\.1\.0:/ }));
  await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/widgets/weather/github/update'))).toBe(true));
});

test('a widget package taken by another origin is replaced only after a confirmation', async () => {
  const calls = stub(
    () => [],
    (c) => {
      if (c.url.endsWith('/admin/widgets/github') && (c.body as { replace: boolean }).replace === false)
        return new Response(JSON.stringify({ error: { code: 'id_taken', message: 'x' } }), { status: 409 });
      if (c.url.endsWith('/admin/widgets/github')) return new Response(JSON.stringify(pkg('weather', '2026-01-10T09:00:00Z')), { status: 200 });
    }
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Von GitHub installieren' }));
  const dialog = await screen.findByRole('dialog');
  await choose(within(dialog).getByRole('combobox', { name: 'Art des Pakets' }), 'widget');
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'GitHub-Repository' }), { target: { value: 'acme/weather' } });
  await fireEvent.click(within(dialog).getByRole('checkbox'));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Installieren' }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Ersetzen' }));
  await waitFor(() => expect(calls.filter((c) => c.url.endsWith('/admin/widgets/github')).map((c) => (c.body as { replace: boolean }).replace)).toEqual([false, true]));
});

test('upload dialog: a zip is sent as a package; an uploaded package can be removed after a confirmation', async () => {
  let list: unknown[] = [];
  const calls = stub(
    () => list,
    (c) => {
      if (c.method === 'POST' && c.url.endsWith('/admin/widgets')) {
        list = [pkg('clock', '2026-01-10T09:00:00Z')];
        return new Response(JSON.stringify(list[0]), { status: 200 });
      }
      if (c.method === 'DELETE') {
        list = [];
        return new Response(null, { status: 204 });
      }
    }
  );
  const { container } = render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Widget-Paket hochladen' }));
  const dialog = await screen.findByRole('dialog');
  const send = within(dialog).getByRole('button', { name: 'Hochladen' }) as HTMLButtonElement;
  expect(send.disabled).toBe(true); // no file yet
  const input = dialog.querySelector('input[type=file]') as HTMLInputElement;
  await fireEvent.change(input, { target: { files: [new File(['zip'], 'clock.zip', { type: 'application/zip' })] } });
  await waitFor(() => expect(send.disabled).toBe(false));
  await fireEvent.click(send);
  await waitFor(() => expect(container.textContent).toContain('Manuell hochgeladen'));
  expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/widgets'))).toBe(true);
  expect(screen.getByRole('status').textContent).toContain('Neuladen');
  await fireEvent.click(screen.getByRole('button', { name: /^Entfernen:/ }));
  expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Entfernen' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.url.endsWith('/admin/widgets/clock'))).toBe(true));
});
