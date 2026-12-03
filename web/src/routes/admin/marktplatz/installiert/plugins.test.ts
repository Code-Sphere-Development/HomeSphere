// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const plugin = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  name: { de: id, en: id },
  version: '1.0.0',
  builtin: false,
  origin: 'market',
  market_source: 'x',
  enabled: false,
  status: 'disabled',
  last_error: '',
  restarts_24h: 0,
  updated_at: null,
  has_config: false,
  ...extra
});

const rec = (extra: Record<string, unknown> = {}) => ({
  plugin_id: 'tuya',
  repo: 'acme/tuya',
  tag: 'v1.0.0',
  version: '1.0.0',
  latest_tag: 'v1.0.0',
  latest_version: '1.0.0',
  checked_at: null,
  last_error: '',
  update_available: false,
  ...extra
});

type Call = { method: string; url: string; body: unknown };

/** Fetch stub: handler answers by method and path; the list is mutable. */
function stub(list: () => unknown[], on: (c: Call) => Response | undefined = () => undefined) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const c = {
        method: init?.method ?? 'GET',
        url,
        body: init?.body ? JSON.parse(String(init.body)) : undefined
      };
      calls.push(c);
      if (c.method === 'GET' && url.endsWith('/admin/plugins'))
        return new Response(JSON.stringify({ plugins: list() }), {
          status: 200
        });
      if (c.method === 'GET' && url.includes('/admin/market/sources')) return new Response(JSON.stringify({ sources: [] }), { status: 200 });
      return on(c) ?? new Response('{}', { status: 200 });
    })
  );
  return calls;
}

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('install from GitHub needs the trust confirmation, then shows origin and disabled state', async () => {
  let list: unknown[] = [];
  const calls = stub(
    () => list,
    (c) => {
      if (c.url.endsWith('/admin/plugins/github')) {
        list = [plugin('tuya', { origin: 'github', github: rec() })];
        return new Response(JSON.stringify(rec()), { status: 200 });
      }
    }
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Von GitHub installieren' }));
  const dialog = await screen.findByRole('dialog');
  expect(within(dialog).getByText(/nicht signiert/)).toBeTruthy();
  const install = within(dialog).getByRole('button', {
    name: 'Installieren'
  }) as HTMLButtonElement;
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'GitHub-Repository' }), { target: { value: ' acme/tuya ' } });
  expect(install.disabled).toBe(true); // no confirmation yet
  await fireEvent.click(within(dialog).getByRole('checkbox'));
  expect(install.disabled).toBe(false);
  await fireEvent.click(install);
  await waitFor(() => expect(screen.getByText('Nicht geprüft · acme/tuya')).toBeTruthy());
  expect(calls.find((c) => c.url.endsWith('/admin/plugins/github'))!.body).toEqual({ repo: 'acme/tuya' });
  expect(screen.getByRole('status').textContent).toContain('deaktiviert');
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('a failing install keeps the dialog and shows the reason', async () => {
  stub(
    () => [],
    (c) =>
      c.url.endsWith('/admin/plugins/github')
        ? new Response(
            JSON.stringify({
              error: {
                code: 'id_taken',
                message: 'tuya ist ein eingebautes Plugin'
              }
            }),
            { status: 409 }
          )
        : undefined
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Von GitHub installieren' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'GitHub-Repository' }), { target: { value: 'acme/tuya' } });
  await fireEvent.click(within(dialog).getByRole('checkbox'));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Installieren' }));
  await waitFor(() => expect(within(dialog).getByRole('alert').textContent).toContain('schon vergeben'));
});

test('update shows the new version and installs it on click', async () => {
  let list = [
    plugin('tuya', {
      origin: 'github',
      github: rec({
        latest_tag: 'v1.1.0',
        latest_version: '1.1.0',
        update_available: true
      })
    })
  ];
  const calls = stub(
    () => list,
    (c) => {
      if (c.url.endsWith('/tuya/github/update')) {
        list = [
          plugin('tuya', {
            origin: 'github',
            version: '1.1.0',
            github: rec({ tag: 'v1.1.0', version: '1.1.0' })
          })
        ];
        return new Response(JSON.stringify(rec({ version: '1.1.0' })), {
          status: 200
        });
      }
    }
  );
  render(Page);
  expect(await screen.findByText('1.0.0 → 1.1.0')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: /^Aktualisieren auf 1\.1\.0:/ }));
  await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/plugins/tuya/github/update'))).toBe(true));
  await waitFor(() => expect(screen.getByRole('status').textContent).toContain('von 1.0.0 auf 1.1.0'));
});

test('a plugin without files is listed and can be fetched again', async () => {
  const calls = stub(() => [plugin('tuya', { origin: 'github', status: 'missing', github: rec() })]);
  render(Page);
  expect(await screen.findByText('Dateien fehlen')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /^Aktivieren:/ })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: /^Aktualisieren auf 1\.0\.0:/ }));
  await waitFor(() => expect(calls.some((c) => c.url.endsWith('/admin/plugins/tuya/github/update'))).toBe(true));
  await waitFor(() => expect(screen.getByRole('status').textContent).toMatch(/deaktiviert/));
});

test('removing a GitHub plugin needs a confirmation', async () => {
  let list = [plugin('tuya', { origin: 'github', github: rec() })];
  const calls = stub(
    () => list,
    (c) => {
      if (c.method === 'DELETE') {
        list = [];
        return new Response(null, { status: 204 });
      }
    }
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: /^Entfernen:/ }));
  expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
  const dialog = await screen.findByRole('dialog');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Entfernen' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.url.endsWith('/admin/plugins/tuya'))).toBe(true));
  await waitFor(() => expect(screen.getByRole('status').textContent).toContain('entfernt'));
});

test('the check button reports an up-to-date plugin; other origins have no GitHub buttons', async () => {
  const calls = stub(
    () => [plugin('tuya', { origin: 'github', github: rec() }), plugin('hue', { origin: 'bundled' })],
    (c) => (c.url.endsWith('/tuya/github/check') ? new Response(JSON.stringify(rec()), { status: 200 }) : undefined)
  );
  render(Page);
  await screen.findByText('hue');
  expect(screen.getAllByRole('button', { name: /^Entfernen:/ })).toHaveLength(1);
  await fireEvent.click(screen.getByRole('button', { name: /^Nach Updates suchen:/ }));
  await waitFor(() => expect(screen.getByRole('status').textContent).toContain('ist aktuell'));
  expect(calls.some((c) => c.url.endsWith('/tuya/github/check'))).toBe(true);
});

test('the install dialog cannot be cancelled while the install runs', async () => {
  let finish: (r: Response) => void = () => {};
  stub(
    () => [],
    (c) => (c.url.endsWith('/admin/plugins/github') ? (new Promise<Response>((res) => (finish = res)) as unknown as Response) : undefined)
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Von GitHub installieren' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'GitHub-Repository' }), { target: { value: 'acme/tuya' } });
  await fireEvent.click(within(dialog).getByRole('checkbox'));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Installieren' }));
  const cancel = within(dialog).getByRole('button', { name: 'Abbrechen' }) as HTMLButtonElement;
  await waitFor(() => expect(cancel.disabled).toBe(true));
  await fireEvent.keyDown(dialog, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).not.toBeNull();
  finish(new Response(JSON.stringify(rec()), { status: 200 }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

test('"Nach Updates suchen" is busy while it runs, then shows the summary and errors and reloads the list', async () => {
  let list: unknown[] = [plugin('tuya', { origin: 'github', github: rec() })];
  let finish!: (r: Response) => void;
  const calls = stub(
    () => list,
    (c) => {
      if (c.method === 'POST' && c.url.endsWith('/admin/plugins/check-updates')) return new Promise<Response>((r) => (finish = r)) as unknown as Response;
    }
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Nach Updates suchen' }));
  const busy = (await screen.findByRole('button', { name: 'Suche läuft …' })) as HTMLButtonElement;
  expect(busy.disabled).toBe(true);
  list = [plugin('tuya', { origin: 'github', github: rec({ latest_version: '1.2.0', update_available: true }) })];
  finish(
    new Response(
      JSON.stringify({ checked: 3, updates: [{ type: 'plugin', id: 'tuya', name: 'tuya', installed: '1.0.0', latest: '1.2.0' }], errors: [{ id: 'src', error: 'source unreachable' }] }),
      { status: 200 }
    )
  );
  await waitFor(() => expect(screen.getByText('3 geprüft, 1 Update verfügbar.')).toBeTruthy());
  expect(screen.getByText('src: source unreachable')).toBeTruthy();
  await waitFor(() => expect(screen.getByText('1.0.0 → 1.2.0')).toBeTruthy());
  // first load, reload of the page, reload of the banner state
  await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.url.endsWith('/admin/plugins')).length).toBe(3));
  await waitFor(() => expect((screen.getByRole('button', { name: 'Nach Updates suchen' }) as HTMLButtonElement).disabled).toBe(false));
});

test('a market plugin with a newer version shows it and is updated with one click (a marketplace job)', async () => {
  const calls = stub(
    () => [plugin('demo')],
    (c) => {
      if (c.url.endsWith('/admin/market/installed') && c.method === 'GET')
        return new Response(
          JSON.stringify({ installed: [{ type: 'plugin', id: 'demo', source: 'x', source_name: 'X', name: { de: 'demo' }, icon: '', version: '1.0.0', previous_version: '', state: 'installed', error: '', update_available: true, update_version: '2.0.0', crashing: false }] }),
          { status: 200 }
        );
      if (c.url.endsWith('/admin/market/installed/plugin/demo/update')) return new Response(JSON.stringify({ job_id: 'j1' }), { status: 200 });
      if (c.url.includes('/admin/market/jobs/j1')) return new Response(JSON.stringify({ id: 'j1', step: 'done', done: true, error: '' }), { status: 200 });
    }
  );
  render(Page);
  await waitFor(() => expect(screen.getByText('1.0.0 → 2.0.0')).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: /Auf 2\.0\.0 aktualisieren: demo/ }));
  await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/market/installed/plugin/demo/update'))).toBe(true));
});
