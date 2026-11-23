// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

// happy-dom resolves the chosen option through :checked (as in AccessEditor.test.ts).
const choose = async (select: HTMLSelectElement, value: string) => {
  const orig = select.querySelector.bind(select);
  select.querySelector = ((q: string) => (q === ':checked' ? [...select.options].find((o) => o.value === value) : orig(q))) as typeof select.querySelector;
  await fireEvent.change(select, { target: { value } });
};

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const templates = [
  { id: 'energy', title: 'Energie', icon: 'mdi:flash', available: true, exists: false, source: 'builtin' },
  {
    id: 'wohnzimmer-kompakt',
    title: 'Wohnzimmer kompakt',
    titles: { de: 'Wohnzimmer kompakt', en: 'Living room' },
    icon: 'mdi:sofa',
    available: true,
    exists: false,
    source: 'market',
    slots: [
      { id: 'light', kind: 'capability', capability_type: 'switch', label: { de: 'Licht' }, optional: false },
      { id: 'room', kind: 'area', label: { de: 'Raum' }, optional: true }
    ]
  }
];
const devices = [
  {
    id: 'd1',
    name: 'Stehlampe',
    area: { id: 'w', name: 'Wohnzimmer', position: 0 },
    is_group: false,
    capabilities: [{ id: 'c1', key: 'on', name: 'Schalter', type: 'switch', device_id: 'd1' }]
  }
];

test('template slot step requires required slots before the dashboard is created', async () => {
  let posted: unknown = null;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/admin/dashboards') && init?.method === 'POST') {
        posted = JSON.parse(String(init.body));
        return json({ id: 'n', slug: 'n', title: 'x', icon: '', nav_icon: null, show_in_sidebar: true, position: 1, template: null, created_at: '' }, 201);
      }
      if (url.endsWith('/admin/dashboards')) return json({ dashboards: [] });
      if (url.endsWith('/dashboards/templates')) return json({ templates });
      if (url.endsWith('/admin/users')) return json({ users: [] });
      if (url.endsWith('/admin/roles')) return json({ roles: [] });
      if (url.endsWith('/devices')) return json({ devices });
      if (url.endsWith('/admin/areas')) return json({ areas: [{ id: 'w', name: 'Wohnzimmer', position: 0 }] });
      return json({});
    })
  );
  render(Page);
  await waitFor(() => expect(screen.getByRole('button', { name: 'Dashboard anlegen' })).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: 'Dashboard anlegen' }));
  const select = screen.getByLabelText('Vorlage') as HTMLSelectElement;
  await choose(select, 'wohnzimmer-kompakt');
  expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('Wohnzimmer kompakt');
  await fireEvent.click(screen.getByRole('button', { name: 'Weiter' }));
  await waitFor(() => expect(screen.getByText('Plätze zuordnen')).toBeTruthy());
  const create = within(screen.getByRole('dialog')).getByRole('button', { name: 'Dashboard anlegen' });
  expect(create.hasAttribute('disabled')).toBe(true);
  expect(screen.getByText('Noch zuzuordnen: Licht')).toBeTruthy();
  const light = screen.getByLabelText(/Licht/) as HTMLSelectElement;
  expect([...light.options].map((o) => o.textContent)).toEqual(['Bitte wählen', 'Wohnzimmer · Stehlampe · Schalter']);
  await choose(light, 'c1');
  expect(create.hasAttribute('disabled')).toBe(false);
  await fireEvent.click(create);
  await waitFor(() => expect(posted).not.toBeNull());
  expect(posted).toMatchObject({ template: 'wohnzimmer-kompakt', slots: { light: 'c1' } });
  expect((posted as { slots: Record<string, string> }).slots).not.toHaveProperty('room');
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
  const buttons = await screen.findAllByRole('button', { name: 'In eigenes Dashboard umwandeln' });
  expect(buttons).toHaveLength(1); // only the standard dashboard; Aufgaben follows each viewer's rights
  expect(screen.getByText('Nicht umwandelbar')).toBeTruthy();
  await fireEvent.click(buttons[0]);
  await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'In eigenes Dashboard umwandeln' }));
  await waitFor(() => expect(converted).toBe('/api/v1/admin/dashboards/std/convert'));
});
