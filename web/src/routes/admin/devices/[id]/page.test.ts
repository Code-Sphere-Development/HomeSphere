// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { subscribe } from '$lib/ws';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'd1' }, url: new URL('http://x/admin/devices/d1') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$lib/ws', async (orig) => ({ ...(await orig<typeof import('$lib/ws')>()), subscribe: vi.fn(), unsubscribe: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

// The admin view of a capability (our settings) and the viewer view (state, commands).
const adminCap = (id: string, name: string, type: string, display_type: string, over: Record<string, unknown> = {}) => ({
  id,
  device_id: 'd1',
  key: id,
  name,
  type,
  display_override: '',
  display_type,
  security_relevant: false,
  confirms_state: true,
  require_pin: false,
  expected_offline: false,
  offline_windows: [],
  stale_after_seconds: null,
  position: 0,
  availability: 'available',
  ...over
});
const viewCap = (id: string, name: string, type: string, display_type: string, reported: unknown, commands: string[], over: Record<string, unknown> = {}) => ({
  id,
  device_id: 'd1',
  key: id,
  name,
  type,
  display_type,
  security_relevant: false,
  require_pin: false,
  confirms_state: true,
  attributes: {},
  level: 'control',
  state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
  commands,
  ...over
});
const SWITCH = ['turn_on', 'turn_off', 'toggle'];

let fetchMock: ReturnType<typeof vi.fn>;
const calls = (method: string, url: string) =>
  fetchMock.mock.calls.filter(([u, init]) => u === url && ((init as RequestInit | undefined)?.method ?? 'GET') === method);
const body = (call: unknown[]) => JSON.parse((call[1] as RequestInit).body as string);

beforeEach(() => {
  locale.set('de');
  vi.mocked(subscribe).mockClear();
  fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    if (url === '/api/v1/admin/devices')
      return json({
        devices: [
          {
            id: 'd1',
            name: 'Steckdose Flur',
            area_id: null,
            manufacturer: 'Acme',
            model: 'Plug 2',
            category: '',
            is_group: false,
            area_from_import: false,
            created_at: '',
            capabilities: [
              adminCap('bat', 'Batterie', 'sensor', 'battery'),
              adminCap('sw', 'Steckdose', 'switch', 'outlet'),
              adminCap('sec', 'Tor', 'switch', 'switch', { security_relevant: true, require_pin: true }),
              adminCap('pin', 'Safe', 'switch', 'switch', { require_pin: true }),
              adminCap('ro', 'Relais', 'switch', 'switch')
            ],
            sources: [],
            availability: 'available'
          }
        ]
      });
    if (url === '/api/v1/devices/d1')
      return json({
        id: 'd1',
        name: 'Steckdose Flur',
        area: null,
        manufacturer: 'Acme',
        model: 'Plug 2',
        category: '',
        is_group: false,
        capabilities: [
          viewCap('bat', 'Batterie', 'sensor', 'battery', { value: 100, unit: '%' }, []),
          viewCap('sw', 'Steckdose', 'switch', 'outlet', { on: false }, SWITCH),
          viewCap('sec', 'Tor', 'switch', 'switch', { on: false }, SWITCH, { security_relevant: true }),
          viewCap('pin', 'Safe', 'switch', 'switch', { on: false }, SWITCH, { require_pin: true }),
          // Reported only, no commands: no toggle, so the value line says it.
          viewCap('ro', 'Relais', 'switch', 'switch', { on: true }, [])
        ]
      });
    if (url === '/api/v1/admin/areas') return json({ areas: [], floors: [] });
    if (url === '/api/v1/admin/users') return json({ users: [] });
    if (method === 'POST' && url.endsWith('/command')) return json({ pending: false, skipped: [] });
    if (method === 'PATCH' && url.startsWith('/api/v1/admin/capabilities/')) return json({});
    return json({}, 404);
  });
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

// A capability is one row (a group with its name) in a group box.
const card = async (name: string) => within(await screen.findByRole('group', { name }));

test('each capability shows its formatted live value; exactly the device capabilities are watched', async () => {
  render(Page);
  const bat = await card('Batterie');
  expect(bat.getByText('100 %')).toBeTruthy();
  await waitFor(() => expect(vi.mocked(subscribe)).toHaveBeenCalledWith(['bat', 'sw', 'sec', 'pin', 'ro']));
  // A switch with a toggle has no extra value line; one without shows its state.
  expect((await card('Steckdose')).queryByText('Aus')).toBeNull();
  const ro = await card('Relais');
  expect(ro.getByText('An')).toBeTruthy();
  expect(ro.queryByRole('switch')).toBeNull();
});

test('a switch capability shows a toggle that sends the command', async () => {
  render(Page);
  const sw = await card('Steckdose');
  await fireEvent.click(sw.getByRole('switch', { name: 'Steckdose' }));
  await waitFor(() => expect(calls('POST', '/api/v1/capabilities/sw/command')).toHaveLength(1));
  expect(body(calls('POST', '/api/v1/capabilities/sw/command')[0])).toEqual({ name: 'turn_on', args: {}, confirm: false });
});

test('a security relevant switch asks for confirmation first', async () => {
  render(Page);
  const sec = await card('Tor');
  await fireEvent.click(sec.getByRole('switch', { name: 'Tor' }));
  await screen.findByRole('dialog');
  expect(calls('POST', '/api/v1/capabilities/sec/command')).toHaveLength(0);
  await fireEvent.click(screen.getByRole('button', { name: 'Ausführen' }));
  await waitFor(() => expect(calls('POST', '/api/v1/capabilities/sec/command')).toHaveLength(1));
  expect(body(calls('POST', '/api/v1/capabilities/sec/command')[0])).toEqual({ name: 'turn_on', args: {}, confirm: true });
});

test('a PIN protected switch asks for the PIN before sending', async () => {
  render(Page);
  const pin = await card('Safe');
  await fireEvent.click(pin.getByRole('switch', { name: 'Safe' }));
  const dlg = within(await screen.findByRole('dialog'));
  expect(calls('POST', '/api/v1/capabilities/pin/command')).toHaveLength(0);
  await fireEvent.input(dlg.getByLabelText('PIN'), { target: { value: '1234' } });
  await fireEvent.click(dlg.getByRole('button', { name: 'Bestätigen' }));
  await waitFor(() => expect(calls('POST', '/api/v1/capabilities/pin/command')).toHaveLength(1));
  expect(body(calls('POST', '/api/v1/capabilities/pin/command')[0])).toEqual({ name: 'turn_on', args: {}, confirm: false, pin: '1234' });
});

test('a sensor offers neither PIN nor "security relevant": both only guard commands', async () => {
  render(Page);
  const bat = await card('Batterie');
  await fireEvent.click(bat.getByRole('button', { name: /^Einstellungen/ }));
  const dlg = within(await screen.findByRole('dialog'));
  expect(dlg.queryByLabelText('PIN nötig')).toBeNull();
  expect(dlg.queryByLabelText(/Sicherheitsrelevant/)).toBeNull();
});

test('disabled capabilities fold away and the choice is remembered in the browser', async () => {
  localStorage.removeItem('homesphere.device.disabledOpen');
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      const caps = data.devices[0].capabilities;
      caps.push({ ...caps[0], id: 'diag', key: 'diag', name: 'Rohwert', disabled: true });
      return json(data);
    }
    return base(url, init);
  });
  const { unmount } = render(Page);
  const summary = await screen.findByText('Deaktiviert', { selector: 'h2' });
  // Folded by default: the card is not rendered.
  expect(screen.queryByText('Rohwert')).toBeNull();
  const details = summary.closest('details') as HTMLDetailsElement;
  details.open = true;
  await fireEvent(details, new Event('toggle'));
  expect(await screen.findByText('Rohwert')).toBeTruthy();
  expect(localStorage.getItem('homesphere.device.disabledOpen')).toBe('1');
  unmount();
  // Another device page opens unfolded.
  render(Page);
  expect(await screen.findByText('Rohwert')).toBeTruthy();
});

test('our settings live in the capability\'s „Einstellungen“ dialog; saving there PATCHes as before', async () => {
  render(Page);
  const sec = await card('Tor');
  expect(screen.queryByText('PIN nötig')).toBeNull();
  expect(screen.queryByText(/Sicherheitsrelevant/)).toBeNull();
  expect(screen.queryByText('Zu anderem Gerät verschieben')).toBeNull();

  await fireEvent.click(sec.getByRole('button', { name: /^Einstellungen/ }));
  const dlg = within(await screen.findByRole('dialog'));
  expect((dlg.getByLabelText('PIN nötig') as HTMLInputElement).checked).toBe(true);
  expect((dlg.getByLabelText(/Sicherheitsrelevant/) as HTMLInputElement).checked).toBe(true);
  expect(dlg.getByText('Zu anderem Gerät verschieben')).toBeTruthy();
  await fireEvent.click(dlg.getByLabelText('PIN nötig'));
  await fireEvent.click(dlg.getByRole('button', { name: 'Speichern' }));

  await waitFor(() => expect(calls('PATCH', '/api/v1/admin/capabilities/sec')).toHaveLength(1));
  expect(body(calls('PATCH', '/api/v1/admin/capabilities/sec')[0])).toEqual({
    name: 'Tor',
    display_override: '',
    security_relevant: true,
    require_pin: false,
    expected_offline: false,
    disabled: false,
    offline_windows: [],
    stale_after_seconds: 0
  });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

test('disabling a device happens in the edit dialog and asks first', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) =>
    (init?.method ?? 'GET') === 'PATCH' && url === '/api/v1/admin/devices/d1' ? json({}) : base(url, init)
  );
  render(Page);
  await card('Steckdose');
  expect(screen.queryByText('Deaktiviert', { selector: '.badge' })).toBeNull();
  // No separate button on the page any more.
  expect(screen.queryByRole('button', { name: 'Deaktivieren' })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const edit = within(await screen.findByRole('dialog'));
  await fireEvent.click(edit.getByRole('checkbox', { name: 'Gerät deaktiviert' }));
  await fireEvent.click(edit.getByRole('button', { name: 'Speichern' }));
  // The confirmation comes before anything is sent.
  await waitFor(() => expect(screen.getAllByRole('dialog').length).toBe(2));
  const ask = within(screen.getAllByRole('dialog').at(-1)!);
  expect(ask.getByText(/wird deaktiviert/)).toBeTruthy();
  expect(calls('PATCH', '/api/v1/admin/devices/d1')).toHaveLength(0);
  await fireEvent.click(ask.getByRole('button', { name: 'Deaktivieren' }));
  await waitFor(() => expect(calls('PATCH', '/api/v1/admin/devices/d1')).toHaveLength(1));
  expect(body(calls('PATCH', '/api/v1/admin/devices/d1')[0])).toMatchObject({ disabled: true });
});

test('a disabled device is flagged, offers no viewer form and is enabled again in the edit dialog', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      data.devices[0].disabled = true;
      return json(data);
    }
    if (url === '/api/v1/devices/d1') return json({ error: { code: 'not_found', message: 'not found' } }, 404);
    if ((init?.method ?? 'GET') === 'PATCH' && url === '/api/v1/admin/devices/d1') return json({});
    return base(url, init);
  });
  render(Page);
  await screen.findByText('Deaktiviert', { selector: '.badge' });
  expect(screen.getByRole('status').textContent).toMatch(/nur hier in der Verwaltung sichtbar/);
  expect(screen.queryByRole('alert')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const edit = within(await screen.findByRole('dialog'));
  const box = edit.getByRole('checkbox', { name: 'Gerät deaktiviert' }) as HTMLInputElement;
  expect(box.checked).toBe(true);
  await fireEvent.click(box);
  await fireEvent.click(edit.getByRole('button', { name: 'Speichern' }));
  // Enabling needs no confirmation.
  await waitFor(() => expect(calls('PATCH', '/api/v1/admin/devices/d1')).toHaveLength(1));
  expect(body(calls('PATCH', '/api/v1/admin/devices/d1')[0])).toMatchObject({ disabled: false });
});

test('deleting a device happens in the edit dialog, asks first and returns to the list', async () => {
  const { goto } = await import('$app/navigation');
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) =>
    (init?.method ?? 'GET') === 'DELETE' && url === '/api/v1/admin/devices/d1' ? json({}) : base(url, init)
  );
  render(Page);
  await card('Steckdose');
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const edit = within(await screen.findByRole('dialog'));
  await fireEvent.click(edit.getByRole('button', { name: 'Gerät löschen' }));
  await waitFor(() => expect(screen.getAllByRole('dialog').length).toBe(2));
  expect(calls('DELETE', '/api/v1/admin/devices/d1')).toHaveLength(0);
  await fireEvent.click(within(screen.getAllByRole('dialog').at(-1)!).getByRole('button', { name: 'Löschen' }));
  await waitFor(() => expect(calls('DELETE', '/api/v1/admin/devices/d1')).toHaveLength(1));
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledWith('/admin/devices'));
});

test('main function and chips on top, then group boxes: plugin groups first, built-in ones after', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      data.devices[0].capabilities = [
        adminCap('vac', 'Saugroboter', 'vacuum', 'vacuum'),
        adminCap('bat', 'Akku', 'sensor', 'battery'),
        adminCap('err', 'Fehler', 'sensor', 'text'),
        adminCap('sw', 'Teppich-Boost', 'switch', 'switch'),
        adminCap('mode', 'Saugstufe', 'select', 'select'),
        adminCap('wear', 'Filter', 'sensor', 'sensor'),
        adminCap('btn', 'Orten', 'button', 'button')
      ];
      return json(data);
    }
    if (url === '/api/v1/devices/d1') {
      const data = await (await base(url, init)).json();
      data.capabilities = [
        viewCap('vac', 'Saugroboter', 'vacuum', 'vacuum', { state: 'docked' }, ['start', 'pause']),
        viewCap('bat', 'Akku', 'sensor', 'battery', { value: 100, unit: '%' }, []),
        viewCap('err', 'Fehler', 'sensor', 'text', { value: 'Wischpad zu nass', problem: true }, [], { attributes: { featured: true, group: 'Basis Station' } }),
        viewCap('sw', 'Teppich-Boost', 'switch', 'switch', { on: false }, SWITCH, { attributes: { group: 'Reinigung' } }),
        viewCap('mode', 'Saugstufe', 'select', 'select', { option: 'low' }, ['select_option'], { attributes: { options: ['low', 'high'], group: 'Reinigung' } }),
        viewCap('wear', 'Filter', 'sensor', 'sensor', { value: 82, unit: '%' }, [], { attributes: { group: 'Basis Station' } }),
        viewCap('btn', 'Orten', 'button', 'button', null, ['press'])
      ];
      return json(data);
    }
    return base(url, init);
  });
  render(Page);
  const hero = within(await screen.findByRole('region', { name: 'Saugroboter' }));
  // The chips of the bar: battery and the featured error (warn-coloured through problem: true).
  expect(hero.getByText('Akku')).toBeTruthy();
  expect(hero.getByText('Wischpad zu nass').closest('.chip')?.getAttribute('data-problem')).toBe('true');
  expect(hero.getByText('Akku').closest('.chip')?.getAttribute('data-problem')).toBeNull();
  const titles = (await screen.findAllByRole('heading', { level: 2 })).map((h) => h.textContent?.replace(/\d+$/, '').trim());
  expect(titles.filter((t) => ['Basis Station', 'Reinigung', 'Aktionen', 'Sensoren'].includes(t ?? ''))).toEqual(['Basis Station', 'Reinigung', 'Aktionen', 'Sensoren']);
  // Inside the group: the input first, then the switch; the featured error stays a row of its group too.
  const reinigung = screen.getByRole('region', { name: /Reinigung/ });
  const rows = within(reinigung).getAllByRole('group').map((g) => g.getAttribute('aria-label'));
  expect(rows).toEqual(['Saugstufe', 'Teppich-Boost']);
  expect(within(screen.getByRole('region', { name: /Basis Station/ })).getAllByRole('group').map((g) => g.getAttribute('aria-label'))).toEqual(['Fehler', 'Filter']);
});

test('a light is no main bar but a box of its own with one row per part', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      data.devices[0].capabilities.push(adminCap('li', 'Licht', 'light', 'light'));
      return json(data);
    }
    if (url === '/api/v1/devices/d1') {
      const data = await (await base(url, init)).json();
      data.capabilities.push(
        viewCap('li', 'Licht', 'light', 'light', { on: true, brightness: 40 }, ['turn_on', 'turn_off', 'set_brightness'])
      );
      return json(data);
    }
    return base(url, init);
  });
  const { container } = render(Page);
  const panel = within(await screen.findByRole('region', { name: /Licht/ }));
  await waitFor(() => expect(panel.getAllByRole('group').map((r) => r.getAttribute('aria-label'))).toEqual(['An/Aus', 'Helligkeit']));
  expect(container.querySelector('.cap-hero')).toBeNull();
  await fireEvent.change(panel.getByRole('slider', { name: 'Licht: Helligkeit' }), { target: { value: '70' } });
  await waitFor(() => expect(calls('POST', '/api/v1/capabilities/li/command')).toHaveLength(1));
  expect(body(calls('POST', '/api/v1/capabilities/li/command')[0])).toMatchObject({ name: 'set_brightness', args: { value: 70 } });
});

test('a light with a plugin group joins that box, its rows first', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      data.devices[0].capabilities.push(adminCap('li', 'Licht', 'light', 'light'));
      return json(data);
    }
    if (url === '/api/v1/devices/d1') {
      const data = await (await base(url, init)).json();
      for (const c of data.capabilities) if (c.id === 'sw') c.attributes = { group: 'Lampe' };
      data.capabilities.push(
        viewCap('li', 'Licht', 'light', 'light', { on: true, brightness: 40 }, ['turn_on', 'turn_off', 'set_brightness'], {
          attributes: { group: 'Lampe' }
        })
      );
      return json(data);
    }
    return base(url, init);
  });
  render(Page);
  const panel = within(await screen.findByRole('region', { name: /Lampe/ }));
  await waitFor(() =>
    expect(panel.getAllByRole('group').map((r) => r.getAttribute('aria-label'))).toEqual(['An/Aus', 'Helligkeit', 'Steckdose'])
  );
  expect(screen.getAllByRole('heading', { level: 2, name: /Lampe/ })).toHaveLength(1);
  // The head counts the visible rows: two light parts and the switch.
  expect(screen.getByRole('heading', { level: 2, name: /Lampe/ }).textContent).toMatch(/3$/);
});

test('several lights in one box name their rows after the light', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      data.devices[0].capabilities.push(adminCap('a', 'Decke', 'light', 'light'), adminCap('b', 'Spot', 'light', 'light'));
      return json(data);
    }
    if (url === '/api/v1/devices/d1') {
      const data = await (await base(url, init)).json();
      for (const [id, name] of [['a', 'Decke'], ['b', 'Spot']])
        data.capabilities.push(viewCap(id, name, 'light', 'light', { on: true }, ['turn_on', 'turn_off', 'set_brightness'], { attributes: { group: 'Lampe' } }));
      return json(data);
    }
    return base(url, init);
  });
  render(Page);
  const panel = within(await screen.findByRole('region', { name: /Lampe/ }));
  await waitFor(() =>
    expect(panel.getAllByRole('group').map((r) => r.getAttribute('aria-label'))).toEqual([
      'Decke · An/Aus',
      'Decke · Helligkeit',
      'Spot · An/Aus',
      'Spot · Helligkeit'
    ])
  );
});

test('the own box of a light counts its rows like the other boxes', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices') {
      const data = await (await base(url, init)).json();
      data.devices[0].capabilities.push(adminCap('li', 'Licht', 'light', 'light'));
      return json(data);
    }
    if (url === '/api/v1/devices/d1') {
      const data = await (await base(url, init)).json();
      data.capabilities.push(viewCap('li', 'Licht', 'light', 'light', { on: true }, ['turn_on', 'turn_off', 'set_brightness']));
      return json(data);
    }
    return base(url, init);
  });
  render(Page);
  const h = await screen.findByRole('heading', { level: 2, name: /Licht/ });
  await waitFor(() => expect(h.textContent).toMatch(/2$/));
});

// Serves the device with the given category (admin list and viewer view).
function withCategory(category: string) {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/admin/devices' || url === '/api/v1/devices/d1') {
      const data = await (await base(url, init)).json();
      (data.devices ? data.devices[0] : data).category = category;
      return json(data);
    }
    if ((init?.method ?? 'GET') === 'PATCH' && url === '/api/v1/admin/devices/d1') return json({});
    return base(url, init);
  });
}

// Chooses an option. happy-dom does not know ":checked", which Svelte's select binding queries on
// "change", so the query is answered from the selected index.
async function choose(sel: HTMLSelectElement, value: string) {
  const query = sel.querySelector.bind(sel);
  sel.querySelector = ((q: string) => (q === ':checked' ? sel.options[sel.selectedIndex] : query(q))) as typeof sel.querySelector;
  sel.value = value;
  await fireEvent.change(sel);
  expect(sel.value).toBe(value);
}

async function openEdit() {
  await screen.findByRole('group', { name: 'Batterie' });
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  return within(await screen.findByRole('dialog'));
}

test('the device type is a selection; "Lampe" is saved as category "lamp"', async () => {
  withCategory('');
  render(Page);
  const edit = await openEdit();
  const sel = edit.getByLabelText(/^Gerätetyp/) as HTMLSelectElement;
  expect(Array.from(sel.options).map((o) => o.value)).toEqual(['', 'lamp', 'outlet', 'heating', 'window', 'door', 'desk', 'phone', 'watch', 'tablet']);
  expect(sel.options[0].textContent).toContain('Automatisch');
  expect(edit.getByText(/zeigt sie als Licht/)).toBeTruthy();
  await choose(sel, 'lamp');
  await fireEvent.click(edit.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls('PATCH', '/api/v1/admin/devices/d1')).toHaveLength(1));
  expect(body(calls('PATCH', '/api/v1/admin/devices/d1')[0])).toMatchObject({ category: 'lamp' });
});

test('"Automatisch" saves an empty category', async () => {
  withCategory('outlet');
  render(Page);
  const edit = await openEdit();
  const sel = edit.getByLabelText(/^Gerätetyp/) as HTMLSelectElement;
  expect(sel.value).toBe('outlet');
  await choose(sel, '');
  await fireEvent.click(edit.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls('PATCH', '/api/v1/admin/devices/d1')).toHaveLength(1));
  expect(body(calls('PATCH', '/api/v1/admin/devices/d1')[0])).toMatchObject({ category: '' });
});

test('an unknown existing category stays selectable and is kept on save', async () => {
  withCategory('sonstwas');
  render(Page);
  const edit = await openEdit();
  const sel = edit.getByLabelText(/^Gerätetyp/) as HTMLSelectElement;
  expect(sel.value).toBe('sonstwas');
  expect(Array.from(sel.options).map((o) => o.value)).toContain('sonstwas');
  await fireEvent.click(edit.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls('PATCH', '/api/v1/admin/devices/d1')).toHaveLength(1));
  expect(body(calls('PATCH', '/api/v1/admin/devices/d1')[0])).toMatchObject({ category: 'sonstwas' });
});

test('the meta line shows the translated device type', async () => {
  withCategory('lamp');
  render(Page);
  await screen.findByRole('group', { name: 'Batterie' });
  expect(screen.getByText('Lampe / Licht', { selector: 'b' })).toBeTruthy();
});

test('on "automatic" the meta line and the selection name what the device is (its main capability), not a dash', async () => {
  render(Page);
  await screen.findByRole('group', { name: 'Batterie' });
  // the battery sensor comes first, but the plug is what the device is
  expect(screen.getByText('Automatisch · Steckdose', { selector: 'b' })).toBeTruthy();
  const edit = await openEdit();
  const sel = edit.getByLabelText(/^Gerätetyp/) as HTMLSelectElement;
  expect(sel.options[0].textContent).toBe('Automatisch (Steckdose)');
  expect(sel.options[0].value).toBe('');
});

test('a name wrapped in Markdown marks is shown cleaned, but the edit field holds the stored value', async () => {
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const res = await base(url, init);
    if (url !== '/api/v1/admin/devices') return res;
    const data = await res.json();
    data.devices[0].name = '**ZX-2820**';
    return json(data);
  });
  render(Page);
  expect(await screen.findByRole('heading', { level: 1, name: 'ZX-2820' })).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const edit = within(await screen.findByRole('dialog'));
  expect((edit.getByLabelText('Anzeigename') as HTMLInputElement).value).toBe('**ZX-2820**');
});

test('the meta line names the integration (plugin name), not its ID', async () => {
  const { app } = await import('$lib/stores/app');
  app.update((a) => ({ ...a, plugins: [{ plugin_id: 'tuya', name: { de: 'Tuya' }, pages: [], actions: [] }] }));
  const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>;
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const res = await base(url, init);
    if (url !== '/api/v1/admin/devices') return res;
    const data = await res.json();
    data.devices[0].sources = [{ plugin_id: 'tuya', external_id: 'x', identifiers: [] }];
    return json(data);
  });
  render(Page);
  expect(await screen.findByText('Tuya', { selector: 'b' })).toBeTruthy();
  expect(screen.queryByText('tuya')).toBeNull();
  app.update((a) => ({ ...a, plugins: [] }));
});
