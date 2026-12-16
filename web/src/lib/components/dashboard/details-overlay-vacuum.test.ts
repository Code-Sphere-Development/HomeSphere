// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { session } from '$lib/stores/session';
import { deviceOf, robot, type Options } from '$lib/vacuum-fixture';
import DetailsOverlay from './DetailsOverlay.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$lib/ws', async () => {
  const { readable } = await import('svelte/store');
  return { states: readable(new Map()) };
});

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map(([url, init]) => ({ url: String(url), ...JSON.parse((init as RequestInit).body as string) }));
function open(o: Options = {}, d?: (caps: Capability[]) => Device, readOnly = false) {
  const caps = robot(o);
  return render(DetailsOverlay, { cap: caps[0], device: d ? d(caps) : deviceOf(caps), readOnly, onclose: () => {} });
}

beforeEach(() => {
  locale.set('de');
  session.set({ loaded: true, state: { user: { is_admin: false } } as never });
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test('Staubsauger-Popup: Haupttaste (Starten) im Kopf, vor dem Schließen-Knopf, einmal; sendet start', async () => {
  const { container } = open();
  const head = container.querySelector('.head') as HTMLElement;
  const key = within(head).getByTestId('vacuum-primary');
  expect(key.textContent).toContain('Starten');
  const kids = [...head.children].map((c) => c.tagName + (c.className.includes('head-actions') ? '.actions' : ''));
  expect(kids).toEqual(['H2', 'DIV.actions', 'BUTTON']);
  // Not a second time in the body.
  expect(screen.getAllByTestId('vacuum-primary')).toHaveLength(1);
  expect(container.querySelector('[data-testid="vacuum-panel"] [data-key="primary"]')).toBeNull();
  await fireEvent.click(key);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'start' });
});

test('Staubsauger-Popup: reinigt → Pause im Kopf; pausiert → Fortsetzen', () => {
  const a = open({ vacuumState: 'cleaning' });
  expect(within(a.container.querySelector('.head') as HTMLElement).getByTestId('vacuum-primary').textContent).toContain('Pause');
  cleanup();
  const b = open({ vacuumState: 'paused' });
  expect(within(b.container.querySelector('.head') as HTMLElement).getByTestId('vacuum-primary').textContent).toContain('Fortsetzen');
});

test('Staubsauger-Popup: Raumzeile entfällt, wenn der Titel den Raum schon nennt', () => {
  const a = open({}, (caps) => deviceOf(caps, { name: 'Flur Saugroboter' }));
  expect(a.container.querySelector('.area')).toBeNull();
  cleanup();
  const b = open();
  expect(b.container.querySelector('.area')?.textContent).toBe('Flur');
});

test('Staubsauger-Popup: Körper hat Status, Tasten, Auswahl; Auswahl sendet an die Saugstufe', async () => {
  const { container } = open();
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Angedockt');
  expect(screen.getByTestId('vacuum-battery').textContent).toContain('80 %');
  await fireEvent.click(screen.getByRole('radio', { name: 'Stark' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'select_option', args: { option: 'strong' } });
  expect(sent()[0].url).toContain('c-suction');
  await fireEvent.click(container.querySelector('[data-key="locate"]')!);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent()[1].url).toContain('c-locate');
});

test('Staubsauger-Popup: weitere Funktionen geordnet darunter (Verbrauchsteile, Werte und Einstellungen), nichts fehlt', () => {
  const { container } = open();
  const more = within(container.querySelector('[data-testid="vacuum-more-list"]') as HTMLElement);
  expect(more.getByText('Weitere Funktionen (3)')).toBeTruthy();
  expect(more.getByText('Verbrauchsteile')).toBeTruthy();
  expect(more.getByText('Werte und Einstellungen')).toBeTruthy();
  // The wear sensor, its reset button and the switch: three rows, each with its own control.
  expect(more.getByRole('group', { name: 'Hauptbürste' })).toBeTruthy();
  expect(more.getByRole('group', { name: 'Hauptbürste zurücksetzen' })).toBeTruthy();
  expect(more.getByRole('group', { name: 'Teppichverstärkung' })).toBeTruthy();
});

test('Staubsauger-Popup: ohne weitere Fähigkeiten keine Liste; nur Lesen: keine Haupttaste im Kopf, Zustand sichtbar', () => {
  const a = open({ bare: true });
  expect(a.container.querySelector('[data-testid="vacuum-more-list"]')).toBeNull();
  cleanup();
  const b = open({}, undefined, true);
  expect(screen.queryByTestId('vacuum-primary')).toBeNull();
  expect(screen.getByTestId('vacuum-state').textContent).toBe('Angedockt');
  expect(b.container.querySelector('.head-actions')).toBeNull();
});

test('Staubsauger-Popup: Räume reinigen aus dem Popup sendet clean_rooms mit den Kennungen', async () => {
  open({ rooms: true });
  await fireEvent.click(screen.getByRole('button', { name: 'Bad' }));
  await fireEvent.click(screen.getByRole('button', { name: '1 Räume reinigen' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'clean_rooms', args: { rooms: '2' } });
});

test('Staubsauger-Popup: der Anfangsfokus liegt auf dem Dialog, nicht auf der Haupttaste (ein Enter startet den Roboter nicht)', () => {
  open();
  expect(document.activeElement?.getAttribute('role')).toBe('dialog');
  expect(document.activeElement).not.toBe(screen.getByTestId('vacuum-primary'));
});
