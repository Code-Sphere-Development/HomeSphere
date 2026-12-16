// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const nav = vi.hoisted(() => ({ reloads: 0 }));
vi.mock('$lib/stores/app', async (orig) => ({
  ...(await orig<typeof import('$lib/stores/app')>()),
  reloadNavigation: async () => {
    nav.reloads++;
  }
}));

beforeEach(() => {
  locale.set('de');
  nav.reloads = 0;
});
afterEach(() => vi.unstubAllGlobals());

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const templates = [
  { id: 'energy', title: 'Energie', icon: 'mdi:flash', available: true, exists: false }
];

const dash = (id: string, title: string, position: number, template: string | null = null) => ({
  id,
  slug: id,
  title,
  icon: '',
  nav_icon: null,
  show_in_sidebar: true,
  position,
  template,
  created_at: '',
  access: []
});

function stub(list: ReturnType<typeof dash>[], patched: { url: string; body: unknown }[] = [], posted: unknown[] = []) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'PATCH') {
        patched.push({ url, body: JSON.parse(String(init.body)) });
        return json({});
      }
      if (url.endsWith('/admin/dashboards') && init?.method === 'POST') {
        posted.push(JSON.parse(String(init.body)));
        return json(dash('n', 'x', 9), 201);
      }
      if (url.endsWith('/admin/dashboards')) return json({ dashboards: list });
      if (url.endsWith('/dashboards/templates')) return json({ templates });
      if (url.endsWith('/admin/users')) return json({ users: [] });
      if (url.endsWith('/admin/roles')) return json({ roles: [] });
      return json({});
    })
  );
}

test('no export link, no position column or field; the list follows the dashboard order', async () => {
  stub([dash('c', 'Alpha', 3), dash('a', 'Zeta', 1), dash('b', 'Mitte', 2, 'lighting')]);
  render(Page);
  await screen.findByText('Zeta');
  expect(screen.queryByText('Als Vorlage exportieren')).toBeNull();
  expect(document.querySelector('a[download]')).toBeNull();
  expect(screen.queryByRole('columnheader', { name: 'Position' })).toBeNull();
  const names = screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell')[1].textContent?.trim());
  expect(names).toEqual(['Zeta', 'Mitte', 'Alpha']); // position order, not alphabetical
  await fireEvent.click(screen.getByRole('button', { name: 'Dashboard anlegen' }));
  expect(screen.queryByLabelText('Position')).toBeNull();
  expect(screen.queryByText('Aus dem Marktplatz')).toBeNull();
});

test('the arrows swap two positions with PATCH and are disabled at the ends', async () => {
  const patched: { url: string; body: unknown }[] = [];
  stub([dash('a', 'Anton', 1), dash('b', 'Berta', 2), dash('c', 'Cäsar', 3)], patched);
  render(Page);
  await screen.findByText('Anton');
  expect(screen.getByRole('button', { name: 'Anton nach oben' }).hasAttribute('disabled')).toBe(true);
  expect(screen.getByRole('button', { name: 'Cäsar nach unten' }).hasAttribute('disabled')).toBe(true);
  expect(screen.getByRole('button', { name: 'Anton nach unten' }).hasAttribute('disabled')).toBe(false);
  await fireEvent.click(screen.getByRole('button', { name: 'Berta nach oben' }));
  await waitFor(() => expect(patched).toHaveLength(2));
  expect(patched).toEqual([
    { url: '/api/v1/admin/dashboards/b', body: { position: 1 } },
    { url: '/api/v1/admin/dashboards/a', body: { position: 2 } }
  ]);
  // The sidebar follows the new order without a page reload.
  await waitFor(() => expect(nav.reloads).toBeGreaterThan(0));
});

test('larger screens: dragging a row moves the dashboard there and renumbers the order', async () => {
  const patched: { url: string; body: unknown }[] = [];
  stub([dash('a', 'Anton', 1), dash('b', 'Berta', 2), dash('c', 'Cäsar', 3)], patched);
  render(Page);
  const rowOf = async (name: string) => (await screen.findByText(name)).closest('tr')!;
  const c = await rowOf('Cäsar');
  const a = await rowOf('Anton');
  expect(c.getAttribute('draggable')).toBe('true');
  await fireEvent.dragStart(c);
  await fireEvent.dragOver(a);
  await fireEvent.drop(a);
  await waitFor(() => expect(patched).toHaveLength(3));
  expect(patched).toEqual([
    { url: '/api/v1/admin/dashboards/c', body: { position: 1 } },
    { url: '/api/v1/admin/dashboards/a', body: { position: 2 } },
    { url: '/api/v1/admin/dashboards/b', body: { position: 3 } }
  ]);
});

test('phone: rows are not draggable, the arrows are the way to reorder', async () => {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('max-width'), addEventListener: () => {}, removeEventListener: () => {} }));
  stub([dash('a', 'Anton', 1), dash('b', 'Berta', 2)], []);
  render(Page);
  const row = (await screen.findByText('Anton')).closest('tr')!;
  await waitFor(() => expect(row.getAttribute('draggable')).toBe('false'));
  expect(screen.getByRole('button', { name: 'Anton nach unten' })).toBeTruthy();
});

test('a new dashboard goes to the last place without showing a position', async () => {
  const posted: unknown[] = [];
  stub([dash('a', 'Anton', 1), dash('b', 'Berta', 4)], [], posted);
  render(Page);
  await screen.findByText('Anton');
  await fireEvent.click(screen.getByRole('button', { name: 'Dashboard anlegen' }));
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Neu' } });
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(posted).toHaveLength(1));
  expect(posted[0]).toMatchObject({ title: 'Neu', position: 5, template: '' });
});

test('a standard dashboard is converted here, after a confirmation', async () => {
  let converted = '';
  const list = [
    { id: 'std', slug: 'beleuchtung', title: 'Beleuchtung', icon: '', nav_icon: null, show_in_sidebar: true, position: 1, template: 'lighting', created_at: '', access: [] },
    { id: 'own', slug: 'mein', title: 'Mein', icon: '', nav_icon: null, show_in_sidebar: true, position: 2, template: null, created_at: '', access: [] },
    { id: 'todo', slug: 'aufgaben', title: 'Aufgaben', icon: '', nav_icon: null, show_in_sidebar: true, position: 3, template: 'todo', created_at: '', access: [] }
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/convert') && init?.method === 'POST') {
        converted = url;
        return json({ ...list[0], template: null });
      }
      if (url.endsWith('/admin/dashboards')) return json({ dashboards: list });
      if (url.endsWith('/dashboards/templates')) return json({ templates: [] });
      if (url.endsWith('/admin/users')) return json({ users: [] });
      if (url.endsWith('/admin/roles')) return json({ roles: [] });
      return json({});
    })
  );
  render(Page);
  await screen.findByText('Aufgaben');
  // Converting is part of the edit dialog; the table keeps only edit and delete.
  expect(screen.queryByRole('button', { name: 'In eigenes Dashboard umwandeln' })).toBeNull();
  expect(screen.queryByText('Nicht umwandelbar')).toBeNull();
  const edits = screen.getAllByRole('button', { name: 'Bearbeiten' }); // Beleuchtung, Mein, Aufgaben (by position)
  await fireEvent.click(edits[2]);
  // Aufgaben follows each viewer's rights: nothing to convert.
  expect(within(await screen.findByRole('dialog')).queryByRole('button', { name: 'In eigenes Dashboard umwandeln' })).toBeNull();
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Abbrechen' }));
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[0]);
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'In eigenes Dashboard umwandeln' }));
  const dialogs = await screen.findAllByRole('dialog');
  await fireEvent.click(within(dialogs[dialogs.length - 1]).getByRole('button', { name: 'In eigenes Dashboard umwandeln' }));
  await waitFor(() => expect(converted).toBe('/api/v1/admin/dashboards/std/convert'));
});

test('the edit dialog sends fill_gaps with the PATCH: on by default, off after switching', async () => {
  const patched: { url: string; body: unknown }[] = [];
  stub([dash('a', 'Anton', 1)], patched);
  render(Page);
  await screen.findByText('Anton');
  const save = async (toggle: boolean) => {
    await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
    const dlg = await screen.findByRole('dialog');
    const sw = within(dlg).getByRole('checkbox', { name: 'Platz auffüllen' }) as HTMLInputElement;
    if (toggle) await fireEvent.click(sw);
    await fireEvent.click(within(dlg).getByRole('button', { name: 'Speichern' }));
  };
  await save(false);
  await waitFor(() => expect(patched).toHaveLength(1));
  expect(patched[0].body).toMatchObject({ fill_gaps: true });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await save(true);
  await waitFor(() => expect(patched).toHaveLength(2));
  expect(patched[1].body).toMatchObject({ fill_gaps: false });
});

test('the create dialog has no fill-gaps switch', async () => {
  stub([dash('a', 'Anton', 1)]);
  render(Page);
  await screen.findByText('Anton');
  await fireEvent.click(screen.getByRole('button', { name: 'Dashboard anlegen' }));
  expect(screen.queryByRole('checkbox', { name: 'Platz auffüllen' })).toBeNull();
});

test('a dashboard is deleted from its edit dialog after a confirmation (the dialog closes, the request still names the dashboard)', async () => {
  let deleted = '';
  let list = [
    { id: 'std', slug: 'beleuchtung', title: 'Beleuchtung', icon: '', nav_icon: null, show_in_sidebar: true, position: 1, template: 'lighting', created_at: '', access: [] },
    { id: 'cov', slug: 'rolllaeden', title: 'Rollläden', icon: '', nav_icon: null, show_in_sidebar: true, position: 2, template: 'covers', created_at: '', access: [] }
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') {
        deleted = url;
        list = list.filter((d) => !url.endsWith('/' + d.id));
        return new Response(null, { status: 204 });
      }
      if (url.endsWith('/admin/dashboards')) return json({ dashboards: list });
      if (url.endsWith('/dashboards/templates')) return json({ templates: [] });
      if (url.endsWith('/admin/users')) return json({ users: [] });
      if (url.endsWith('/admin/roles')) return json({ roles: [] });
      return json({});
    })
  );
  render(Page);
  await screen.findByText('Rollläden');
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[1]);
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Löschen' }));
  const dialogs = await screen.findAllByRole('dialog');
  await fireEvent.click(within(dialogs[dialogs.length - 1]).getByRole('button', { name: 'Löschen' }));
  await waitFor(() => expect(deleted).toBe('/api/v1/admin/dashboards/cov'));
  await waitFor(() => expect(screen.queryByText('Rollläden')).toBeNull());
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.queryByRole('dialog')).toBeNull();
});
