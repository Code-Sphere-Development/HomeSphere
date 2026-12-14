// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { url: new URL('http://x/admin/entities') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const cap = (id: string, display_type: string, disabled = false) => ({ id, type: display_type, display_type, name: id, availability: 'available', disabled });
const dev = (id: string, caps: ReturnType<typeof cap>[], is_group = false) => ({
  id,
  name: id,
  area_id: null,
  manufacturer: '',
  model: '',
  category: '',
  is_group,
  capabilities: caps,
  sources: [{ plugin_id: 'p', external_id: id, identifiers: [] }],
  availability: 'available'
});

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url === '/api/v1/admin/devices')
        return json({
          devices: [
            dev('Lampe', [cap('licht', 'light'), cap('strom', 'power', true)]),
            dev('Sensor', [cap('temperatur', 'temperature'), cap('feuchte', 'humidity'), cap('akku', 'battery', true)]),
            dev('Gruppe', [cap('gruppenlicht', 'light')], true)
          ]
        });
      if (url === '/api/v1/admin/areas') return json({ areas: [], floors: [] });
      if (url === '/api/v1/devices') return json({ devices: [] });
      if (url === '/api/v1/admin/plugins') return json({ plugins: [] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('shows the total of all entities (disabled included, groups excluded) and the disabled ones', async () => {
  render(Page);
  await waitFor(() => expect(screen.getByText('Gesamt: 5')).toBeTruthy());
  expect(screen.getByText('Deaktiviert: 2')).toBeTruthy();
  expect(screen.queryByText(/Angezeigt:/)).toBeNull();
});

test('"shown" appears only while a search or filter narrows the list; the total stays', async () => {
  render(Page);
  await waitFor(() => expect(screen.getByText('Gesamt: 5')).toBeTruthy());
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'temp' } });
  await waitFor(() => expect(screen.getByText('Angezeigt: 1')).toBeTruthy());
  expect(screen.getByText('Gesamt: 5')).toBeTruthy();

  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: '' } });
  await waitFor(() => expect(screen.queryByText(/Angezeigt:/)).toBeNull());
  // "Show disabled" lists all five rows: nothing is narrowed, so no "shown".
  await fireEvent.click(screen.getByRole('button', { name: 'Filter' }));
  await fireEvent.click(screen.getByLabelText('Deaktivierte zeigen'));
  await waitFor(() => expect(screen.getAllByRole('row')).toHaveLength(6));
  expect(screen.queryByText(/Angezeigt:/)).toBeNull();
});
