// @vitest-environment happy-dom
import { tick } from 'svelte';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { Dashboard } from '$lib/dashboards';
import { locale } from '$lib/i18n';
import type { LayoutV2 } from '$lib/layout';
import '$lib/widgets/builtin';
import EditMode from './EditMode.svelte';
import Palette from './Palette.svelte';
import { CATEGORIES, categoryCounts, categoryOfType, inCategory, paletteEntries } from './palette';

vi.mock('$app/navigation', () => ({ beforeNavigate: vi.fn(), goto: vi.fn() }));

const dashboard: Dashboard = {
  id: 'dash1',
  slug: 'mein',
  title: 'Mein Dashboard',
  icon: '',
  nav_icon: null,
  show_in_sidebar: true,
  position: 1,
  template: null,
  created_at: ''
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const textTile = (id: string, x: number, y: number, w = 2, h = 1) => ({ id, type: 'text', x, y, w, h });

function serve(widgets: ReturnType<typeof textTile>[]) {
  const layout: LayoutV2 = { version: 2, fit: false, sections: [{ id: 's1', title: 'Wohnzimmer', area_id: '', collapsible: false, widgets }] };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const path = url.replace(/^\/api\/v1/, '').split('?')[0];
      if (path === '/dashboards/mein')
        return json({
          dashboard,
          tabs: [{ id: 'main', title: '', icon: '' }],
          layout: { version: 3, fit: false, tabs: [{ id: 'main', subheader: [], sections: layout.sections }] },
          revision: 1,
          inherited_from: null
        });
      if (path === '/admin/areas') return json({ areas: [] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
}

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
});
afterEach(() => vi.unstubAllGlobals());

function renderEditor() {
  return render(EditMode, { dashboard, devices: [], formFactor: 'phone', onclose: vi.fn() });
}

const tile = (c: HTMLElement, id: string) =>
  waitFor(() => {
    const el = c.querySelector<HTMLElement>(`[data-edit-tile="${id}"]`);
    if (!el) throw new Error('no tile');
    return el;
  });
const area = (c: HTMLElement, id: string) => c.querySelector<HTMLElement>(`[data-edit-tile="${id}"]`)!.style.gridArea.replace(/\s+/g, ' ');

/** Fixed geometry: 4 columns of 100px (step), rows of 72px (step). */
function geometry(el: HTMLElement, widgetH = 1) {
  const grid = el.parentElement!;
  Object.defineProperty(grid, 'clientWidth', { value: 400, configurable: true });
  Object.defineProperty(el, 'offsetHeight', { value: 72 * widgetH, configurable: true });
  el.getBoundingClientRect = () => ({ left: 0, top: 0, width: 100, height: 72, right: 100, bottom: 72, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
}

// --- drag and drop ----------------------------------------------------------------

test('dragging shows a live placeholder and pushes tiles in the way; releasing is one undo step', async () => {
  serve([textTile('a', 0, 0), textTile('b', 2, 0)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  geometry(a);
  expect(container.querySelector('[data-placeholder]')).toBeNull();

  await fireEvent.pointerDown(a, { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
  await fireEvent.pointerMove(a, { pointerId: 1, clientX: 210, clientY: 10 }); // two columns right: onto b
  await waitFor(() => expect(container.querySelector('[data-placeholder]')).not.toBeNull());
  expect((container.querySelector('[data-placeholder]') as HTMLElement).style.gridArea.replace(/\s+/g, ' ')).toBe('1 / 3 / span 1 / span 2');
  expect(area(container, 'b')).toBe('2 / 3 / span 1 / span 2'); // pushed below while held
  expect(area(container, 'a')).toBe('1 / 1 / span 1 / span 2'); // the held tile floats, its cell is unchanged
  expect(a.style.transform).toContain('translate(200px');

  await fireEvent.pointerUp(a, { pointerId: 1, clientX: 210, clientY: 10 });
  await waitFor(() => expect(container.querySelector('[data-placeholder]')).toBeNull());
  expect(area(container, 'a')).toBe('1 / 3 / span 1 / span 2');
  expect(area(container, 'b')).toBe('2 / 3 / span 1 / span 2');

  await fireEvent.click(screen.getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(area(container, 'a')).toBe('1 / 1 / span 1 / span 2'));
  expect(area(container, 'b')).toBe('1 / 3 / span 1 / span 2');
});

test('a tile pushed aside glides once per cell change; further pointer moves do not restart its animation from the moving box', async () => {
  serve([textTile('a', 0, 0), textTile('b', 2, 0)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  const b = await tile(container, 'b');
  geometry(a);
  // b: its layout position follows its grid row; its transformed box also carries the running animation (as in a browser).
  const row = () => Number(b.style.gridArea.split('/')[0]) - 1;
  const animate = vi.fn();
  (b as HTMLElement & { animate: unknown }).animate = animate;
  Object.defineProperty(b, 'offsetTop', { get: () => row() * 72, configurable: true });
  Object.defineProperty(b, 'offsetLeft', { value: 200, configurable: true });
  b.getBoundingClientRect = () => ({ left: 200, top: row() * 72 + animate.mock.calls.length * 37, width: 200, height: 72, right: 400, bottom: 72, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;

  await fireEvent.pointerDown(a, { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
  await fireEvent.pointerMove(a, { pointerId: 1, clientX: 210, clientY: 10 }); // onto b: b is pushed one row down
  await waitFor(() => expect(area(container, 'b')).toBe('2 / 3 / span 1 / span 2'));
  expect(animate).toHaveBeenCalledTimes(1);
  for (const dx of [212, 214, 216, 218]) await fireEvent.pointerMove(a, { pointerId: 1, clientX: dx, clientY: 10 }); // same cell
  await tick();
  expect(animate).toHaveBeenCalledTimes(1);

  await fireEvent.pointerMove(a, { pointerId: 1, clientX: 10, clientY: 300 }); // away: b returns to its cell
  await waitFor(() => expect(area(container, 'b')).toBe('1 / 3 / span 1 / span 2'));
  expect(animate).toHaveBeenCalledTimes(2);
});

test('a drag cancelled by the browser (pointercancel) leaves the layout and the preview untouched', async () => {
  serve([textTile('a', 0, 0), textTile('b', 2, 0)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  geometry(a);
  await fireEvent.pointerDown(a, { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
  await fireEvent.pointerMove(a, { pointerId: 1, clientX: 210, clientY: 10 });
  await waitFor(() => expect(container.querySelector('[data-placeholder]')).not.toBeNull());
  await fireEvent.pointerCancel(a, { pointerId: 1 });
  await waitFor(() => expect(container.querySelector('[data-placeholder]')).toBeNull());
  expect(area(container, 'a')).toBe('1 / 1 / span 1 / span 2');
  expect(area(container, 'b')).toBe('1 / 3 / span 1 / span 2');
  expect(screen.getByRole('button', { name: 'Speichern' }).hasAttribute('disabled')).toBe(true);
});

test('resizing by the corner handle snaps to the sizes the type allows and shows the size', async () => {
  serve([textTile('a', 0, 0, 1, 1)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  geometry(a);
  const handle = within(a).getByRole('button', { name: /^Größe von/ });
  await fireEvent.pointerDown(handle, { button: 0, pointerId: 2, clientX: 0, clientY: 0 });
  await fireEvent.pointerMove(handle, { pointerId: 2, clientX: 900, clientY: 900 }); // far beyond: 4 columns, text max height 4
  await waitFor(() => expect((container.querySelector('[data-placeholder]') as HTMLElement | null)?.style.gridArea.replace(/\s+/g, ' ')).toBe('1 / 1 / span 4 / span 4'));
  expect(container.querySelector('.size-badge')?.textContent).toBe('4×4'); // the tile grows live (one undo step on release)
  await fireEvent.pointerUp(handle, { pointerId: 2, clientX: 900, clientY: 900 });
  await waitFor(() => expect(area(container, 'a')).toBe('1 / 1 / span 4 / span 4'));
});

test('a resize drag in several pointermoves measures from the size at the start, not from the live preview (no overshoot)', async () => {
  serve([textTile('a', 0, 0, 4, 2)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  geometry(a, 2);
  const handle = within(a).getByRole('button', { name: /^Größe von/ });
  await fireEvent.pointerDown(handle, { button: 0, pointerId: 3, clientX: 400, clientY: 144 });
  await fireEvent.pointerMove(handle, { pointerId: 3, clientX: 300, clientY: 144 }); // one column narrower
  await waitFor(() => expect(container.querySelector('.size-badge')?.textContent).toBe('3×2'));
  await fireEvent.pointerMove(handle, { pointerId: 3, clientX: 200, clientY: 288 }); // two columns narrower, two rows taller than the start
  await waitFor(() => expect(container.querySelector('.size-badge')?.textContent).toBe('2×4'));
  await fireEvent.pointerUp(handle, { pointerId: 3, clientX: 200, clientY: 288 });
  await waitFor(() => expect(area(container, 'a')).toBe('1 / 1 / span 4 / span 2'));
});

// --- mini toolbar ---------------------------------------------------------------------

test('the mini toolbar of a tile duplicates it to the first free spot (one undo step) and announces it', async () => {
  serve([textTile('a', 0, 0, 2, 1)]);
  const { container } = renderEditor();
  await tile(container, 'a');
  await fireEvent.click(screen.getByRole('button', { name: /^„Text“ duplizieren/ }));
  await waitFor(() => expect(container.querySelectorAll('[data-edit-tile]').length).toBe(2));
  expect(container.textContent).toContain('dupliziert');
  await fireEvent.click(screen.getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(container.querySelectorAll('[data-edit-tile]').length).toBe(1));
});

test('deleting from the keyboard announces how to undo, and undo brings the tile back', async () => {
  serve([textTile('a', 0, 0, 2, 1)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  await fireEvent.keyDown(a, { key: 'Delete' });
  await waitFor(() => expect(container.querySelector('[data-edit-tile="a"]')).toBeNull());
  await waitFor(() => expect(container.textContent).toContain('Strg+Z'));
  await fireEvent.click(screen.getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(container.querySelector('[data-edit-tile="a"]')).not.toBeNull());
});

// --- toolbar ------------------------------------------------------------------------------

test('toolbar: saving is disabled until something changed, then "Nicht gespeichert" shows; undo and redo follow the history', async () => {
  serve([textTile('a', 0, 0, 2, 1)]);
  const { container } = renderEditor();
  const a = await tile(container, 'a');
  const save = screen.getByRole('button', { name: 'Speichern' });
  const undo = screen.getByRole('button', { name: 'Rückgängig' });
  const redo = screen.getByRole('button', { name: 'Wiederholen' });
  expect(save.hasAttribute('disabled')).toBe(true);
  expect(undo.hasAttribute('disabled')).toBe(true);
  expect(screen.queryByText('Nicht gespeichert')).toBeNull();

  await fireEvent.keyDown(a, { key: 'ArrowRight' });
  await waitFor(() => expect(save.hasAttribute('disabled')).toBe(false));
  expect(screen.getByText('Nicht gespeichert')).toBeTruthy();
  expect(undo.hasAttribute('disabled')).toBe(false);
  expect(redo.hasAttribute('disabled')).toBe(true);

  await fireEvent.click(undo);
  await waitFor(() => expect(redo.hasAttribute('disabled')).toBe(false));
  expect(screen.queryByText('Nicht gespeichert')).toBeNull();
  expect(screen.getByRole('button', { name: 'Fertig' })).toBeTruthy();
  expect(container.querySelector('[role="toolbar"][aria-label="Dashboard bearbeiten"]')).not.toBeNull();
});

test('the grid is visible while editing: one cell per column and row, plus a spare row', async () => {
  serve([textTile('a', 0, 0, 2, 1)]);
  const { container } = renderEditor();
  await tile(container, 'a');
  // phone grid: 4 columns × (1 row + 1 spare)
  expect(container.querySelectorAll('[data-section-grid="s1"] .cells i').length).toBe(8);
});

// --- gallery -------------------------------------------------------------------------------

test('gallery: categories with counts, filtering, search, sizes; adding a widget with settings opens its settings modal', async () => {
  serve([]);
  renderEditor();
  await fireEvent.click((await screen.findAllByRole('button', { name: 'Widget hinzufügen' }))[0]);
  const dialog = await screen.findByRole('dialog');
  const cats = within(dialog).getByRole('group', { name: 'Kategorien' });
  expect(within(cats).getByRole('button', { name: /^Alle/ }).getAttribute('aria-pressed')).toBe('true');
  expect(within(cats).getByRole('button', { name: /^Energie/ })).toBeTruthy();
  expect(within(cats).getByRole('button', { name: /^Kalender & Aufgaben/ })).toBeTruthy();

  await fireEvent.click(within(cats).getByRole('button', { name: /^Energie/ }));
  expect(within(dialog).getByText('Aktuelle Leistung')).toBeTruthy();
  expect(within(dialog).queryByText('Uhr')).toBeNull();
  expect(within(dialog).getAllByText(/^Größe \d+ × \d+/).length).toBeGreaterThan(0);

  await fireEvent.click(within(cats).getByRole('button', { name: /^Alle/ }));
  await fireEvent.input(within(dialog).getByRole('searchbox'), { target: { value: 'termine' } });
  expect(within(dialog).getByText('Termine')).toBeTruthy();
  expect(within(dialog).queryByText('Uhr')).toBeNull();

  await fireEvent.input(within(dialog).getByRole('searchbox'), { target: { value: 'text' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Text hinzufügen' }));
  // the gallery closes, the new tile's settings open (it has a text field)
  await waitFor(() => expect(screen.getByRole('dialog', { name: /^Einstellungen von/ })).toBeTruthy());
});

test('gallery: categories are by what a widget shows; plugin widgets have their own', () => {
  expect(categoryOfType('weather')).toBe('info');
  expect(categoryOfType('calendar_month')).toBe('calendar');
  expect(categoryOfType('task_list')).toBe('calendar');
  expect(categoryOfType('power_list')).toBe('energy');
  expect(categoryOfType('p-demo-chart')).toBe('plugins');
  expect(categoryOfType('x-pack')).toBe('plugins');
  expect(categoryOfType('clock')).toBe('other');
  const entries = paletteEntries([], []);
  expect(entries.every((e) => CATEGORIES.includes(e.category))).toBe(true);
  const counts = categoryCounts(entries);
  expect([...counts.values()].reduce((a, b) => a + b, 0)).toBe(entries.length);
  expect(inCategory(entries, 'energy').every((e) => e.category === 'energy')).toBe(true);
  expect(inCategory(entries, null)).toBe(entries);
});

test('gallery: with no match the list says so; the category falls back to all', async () => {
  const onadd = vi.fn();
  render(Palette, { entries: paletteEntries([], []), sections: [{ id: 's1', title: 'A' }], onadd, oncancel: vi.fn() });
  const dialog = screen.getByRole('dialog');
  await fireEvent.click(within(dialog).getByRole('button', { name: /^Energie/ }));
  await fireEvent.input(within(dialog).getByRole('searchbox'), { target: { value: 'uhr' } });
  expect(within(dialog).getByText('Uhr')).toBeTruthy(); // the energy filter no longer applies
  await fireEvent.input(within(dialog).getByRole('searchbox'), { target: { value: 'gibt-es-nicht' } });
  expect(within(dialog).getByText('Nichts gefunden.')).toBeTruthy();
});

// --- settings ---------------------------------------------------------------------------------

test('settings modal: widget header, grouped fields and the allowed sizes', async () => {
  serve([textTile('a', 0, 0, 2, 1)]);
  const { container } = renderEditor();
  await tile(container, 'a');
  await fireEvent.click(screen.getByRole('button', { name: /^Einstellungen von/ }));
  const dialog = await screen.findByRole('dialog');
  expect(within(dialog).getByText('Widget')).toBeTruthy(); // group heading of the widget's own fields
  expect(within(dialog).getByText('Größe')).toBeTruthy();
  expect(within(dialog).getByText(/Aktuell 2 × 1, erlaubt 1 × 1 bis 12 × 4/)).toBeTruthy();
  expect(within(dialog).getByLabelText('Text')).toBeTruthy();
});
