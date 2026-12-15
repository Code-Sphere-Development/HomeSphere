// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app, type Me } from '$lib/stores/app';
import ProblemList from './ProblemList.svelte';

const me = (isAdmin: boolean) => ({ id: 'u1', username: 'u', display_name: 'U', kind: 'human', locale: 'de', is_admin: isAdmin, role_ids: [], theme: 'auto', user_theme: null }) as Me;
const problems = [
  { kind: 'admin_without_2fa', severity: 'warning', since: '2026-12-01T10:00:00Z', detail: { user_id: 'u2', username: 'anna' } },
  { kind: 'battery_low', severity: 'warning', device_id: 'd1', since: '2026-11-01T10:00:00Z' },
  { kind: 'mqtt_broker_down', severity: 'problem', since: '2026-12-10T10:00:00Z' },
  { kind: 'plugin_down', severity: 'problem', plugin_id: 'zigbee', since: '2026-12-05T10:00:00Z' },
  { kind: 'something_new', severity: 'problem', since: '2026-12-12T10:00:00Z' }
];
const props = { problems, deviceName: (id?: string) => (id === 'd1' ? 'Türsensor' : ''), capName: (id?: string) => id ?? '' };
const rows = () => screen.getAllByRole('listitem');

beforeEach(() => locale.set('de'));
afterEach(() => app.set({ me: null, navigation: null, plugins: [], apps: [] }));

test('problems come before warnings, the oldest first, each with a severity word and an explanation', () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(ProblemList, props);
  const titles = rows().map((r) => within(r).getAllByText(/./)[1].textContent);
  expect(titles).toEqual(['Plugin ausgefallen', 'MQTT-Broker ausgefallen', 'something_new', 'Batterie schwach', 'Admin ohne Zwei-Faktor-Anmeldung']);
  expect(within(rows()[0]).getByText('Problem')).toBeTruthy();
  expect(within(rows()[3]).getByText('Warnung')).toBeTruthy();
  expect(within(rows()[3]).getByText(/Türsensor · Die Batterie ist fast leer/)).toBeTruthy();
  expect(within(rows()[0]).getByText(/seit/)).toBeTruthy();
});

test('administrators get a button to the page that fixes it; an unknown kind keeps raw text and no button', () => {
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(ProblemList, props);
  expect(screen.getByRole('link', { name: 'Plugin prüfen' }).getAttribute('href')).toBe('/admin/plugins/zigbee');
  expect(screen.getByRole('link', { name: 'MQTT prüfen' }).getAttribute('href')).toBe('/admin/mqtt');
  expect(screen.getByRole('link', { name: 'Gerät öffnen' }).getAttribute('href')).toBe('/admin/devices/d1');
  expect(screen.getByRole('link', { name: 'Einrichten' }).getAttribute('href')).toBe('/admin/users/u2');
  expect(screen.getAllByRole('link')).toHaveLength(4);
  expect(within(rows()[2]).queryByRole('link')).toBeNull();
});

test('other users see the explanation but no button', () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(ProblemList, props);
  expect(screen.queryByRole('link')).toBeNull();
  expect(screen.getByText(/Der MQTT-Broker ist eingeschaltet/)).toBeTruthy();
});

test('without problems it says so', () => {
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(ProblemList, { ...props, problems: [] });
  expect(screen.getByText('Keine Probleme.')).toBeTruthy();
});

test('a device with two unreachable values is one row; the values open as members', async () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  const un = (cap: string, since: string) => ({ kind: 'unavailable', severity: 'problem', capability_id: cap, device_id: 'd1', plugin_id: 'tuya', since });
  render(ProblemList, {
    ...props,
    problems: [un('c-temp', '2026-12-09T10:00:00Z'), un('c-hum', '2026-12-08T10:00:00Z')],
    capName: (id?: string) => (id === 'c-temp' ? 'Temperatur' : 'Feuchte')
  });
  expect(rows()).toHaveLength(1);
  expect(within(rows()[0]).getByText(/Türsensor/)).toBeTruthy();
  const toggle = within(rows()[0]).getByRole('button', { name: /2 Werte/ });
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  await fireEvent.click(toggle);
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  expect(within(rows()[0]).getByText('Temperatur')).toBeTruthy();
  expect(within(rows()[0]).getByText('Feuchte')).toBeTruthy();
});
