// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { backgroundFileProblem, MAX_BACKGROUND_BYTES, type Dashboard } from '$lib/dashboards';
import { locale } from '$lib/i18n';
import DashboardSettings from './DashboardSettings.svelte';

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const base: Dashboard = {
  id: 'dash1',
  slug: 'mein',
  title: 'Mein Dashboard',
  icon: 'home',
  nav_icon: null,
  show_in_sidebar: true,
  position: 1,
  template: null,
  created_at: '',
  background: { kind: 'none' }
};
const IMAGE_URL = '/api/v1/dashboards/dash1/background-image?v=h1';

let calls: { method: string; url: string; body?: BodyInit | null }[] = [];
let putStatus = 200;

beforeEach(() => {
  locale.set('de');
  calls = [];
  putStatus = 200;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body });
      if (url.endsWith('/background-image') && method === 'PUT') {
        if (putStatus === 415) return json({ error: { code: 'unsupported_media_type' } }, 415);
        return json({ ...base, background: { kind: 'image', dim: 40, url: IMAGE_URL } });
      }
      if (url.endsWith('/background-image') && method === 'DELETE') return new Response(null, { status: 204 });
      if (method === 'PATCH') return json(base);
      if (url.includes('/me/navigation')) return json({ items: [], start_dashboard_id: null });
      if (url.endsWith('/apps')) return json({ apps: [] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
});

afterEach(() => vi.unstubAllGlobals());

function pick(input: HTMLInputElement, file: File) {
  Object.defineProperty(input, 'files', { value: [file], configurable: true });
  return fireEvent.change(input);
}

function file(name: string, type: string, size = 10): File {
  const f = new File([new Uint8Array(Math.min(size, 16))], name, { type });
  Object.defineProperty(f, 'size', { value: size });
  return f;
}

const fileInput = () => document.querySelector<HTMLInputElement>('input[type="file"]')!;

test('backgroundFileProblem refuses big files and other types', () => {
  expect(backgroundFileProblem(file('a.jpg', 'image/jpeg', MAX_BACKGROUND_BYTES))).toBeNull();
  expect(backgroundFileProblem(file('a.webp', 'image/webp'))).toBeNull();
  expect(backgroundFileProblem(file('a.png', 'image/png', MAX_BACKGROUND_BYTES + 1))).toBe('editor.settings.too_large');
  expect(backgroundFileProblem(file('a.gif', 'image/gif'))).toBe('editor.settings.bad_type');
});

test('the dialog shows the fields, the presets and the own image choice', async () => {
  render(DashboardSettings, { dashboard: base, onclose: vi.fn() });
  const dlg = screen.getByRole('dialog', { name: 'Dashboard-Einstellungen' });
  expect((within(dlg).getByLabelText('Name') as HTMLInputElement).value).toBe('Mein Dashboard');
  expect((within(dlg).getByLabelText('Symbol') as HTMLInputElement).value).toBe('home');
  expect((within(dlg).getByLabelText('Navigationssymbol') as HTMLInputElement).value).toBe('');
  expect((within(dlg).getByLabelText('In der Seitenleiste') as HTMLInputElement).checked).toBe(true);
  const group = within(dlg).getByRole('group', { name: 'Hintergrund' });
  expect(within(group).getAllByRole('radio').map((r) => r.getAttribute('aria-label') ?? r.closest('label')?.textContent?.trim())).toEqual([
    'Kein Hintergrund',
    'Sand',
    'Nebel',
    'Salbei',
    'Abend',
    'Ozean',
    'Glut',
    'Wald',
    'Nacht',
    'Aurora',
    'Eigenes Bild'
  ]);
  expect((within(group).getByRole('radio', { name: 'Kein Hintergrund' }) as HTMLInputElement).checked).toBe(true);
  // No image yet: no darken slider.
  expect(within(dlg).queryByRole('slider', { name: 'Abdunkeln' })).toBeNull();
});

test('picking an image uploads it and shows the preview with the darken slider', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: base, onclose });
  const img = file('haus.jpg', 'image/jpeg', 1000);
  await pick(fileInput(), img);
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  const put = calls.find((c) => c.method === 'PUT')!;
  expect(put.url).toBe('/api/v1/admin/dashboards/dash1/background-image');
  expect(put.body).toBe(img);
  const preview = await waitFor(() => {
    const el = document.querySelector<HTMLImageElement>('img.image-preview');
    if (!el) throw new Error('no preview');
    return el;
  });
  expect(preview.getAttribute('src')).toBe(IMAGE_URL);
  expect((screen.getByRole('radio', { name: 'Eigenes Bild' }) as HTMLInputElement).checked).toBe(true);
  expect((screen.getByRole('slider', { name: 'Abdunkeln' }) as HTMLInputElement).value).toBe('40');
  expect(screen.getByRole('button', { name: 'Bild ersetzen' })).toBeTruthy();
  // Cancelling after an upload still reports a change (the core shows the image already).
  await fireEvent.click(screen.getByRole('button', { name: 'Abbrechen' }));
  expect(onclose).toHaveBeenCalledWith(true);
});

test('a 6 MB file shows the size error without uploading', async () => {
  render(DashboardSettings, { dashboard: base, onclose: vi.fn() });
  await pick(fileInput(), file('gross.jpg', 'image/jpeg', 6 * 1024 * 1024));
  expect((await screen.findByRole('alert')).textContent).toBe('Das Bild ist zu groß (höchstens 5 MB).');
  expect(calls.some((c) => c.method === 'PUT')).toBe(false);
});

test('another file type shows the type error without uploading', async () => {
  render(DashboardSettings, { dashboard: base, onclose: vi.fn() });
  await pick(fileInput(), file('bild.gif', 'image/gif'));
  expect((await screen.findByRole('alert')).textContent).toBe('Nur JPEG, PNG oder WebP.');
  expect(calls.length).toBe(0);
});

test('a type the core refuses (415) shows the type error', async () => {
  putStatus = 415;
  render(DashboardSettings, { dashboard: base, onclose: vi.fn() });
  await pick(fileInput(), file('fake.png', 'image/png'));
  expect((await screen.findByRole('alert')).textContent).toBe('Nur JPEG, PNG oder WebP.');
});

test('an image background saves its dim; removing the image deletes it and falls back to none', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: { ...base, background: { kind: 'image', dim: 40, url: IMAGE_URL } }, onclose });
  await fireEvent.input(screen.getByRole('slider', { name: 'Abdunkeln' }), { target: { value: '60' } });
  expect(screen.getByText('60 %')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Bild entfernen' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
  expect((screen.getByRole('radio', { name: 'Kein Hintergrund' }) as HTMLInputElement).checked).toBe(true);
  expect(document.querySelector('img.image-preview')).toBeNull();
  expect(screen.getByRole('button', { name: 'Bild hochladen' })).toBeTruthy();
});

test('saving an image background sends kind image with the dim, then reloads the navigation', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: { ...base, background: { kind: 'image', dim: 40, url: IMAGE_URL } }, onclose });
  await fireEvent.input(screen.getByRole('slider', { name: 'Abdunkeln' }), { target: { value: '60' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onclose).toHaveBeenCalledWith(true));
  const patch = calls.find((c) => c.method === 'PATCH')!;
  expect(JSON.parse(String(patch.body)).background).toEqual({ kind: 'image', dim: 60 });
  expect(calls.some((c) => c.url.includes('/me/navigation'))).toBe(true);
});

test('choosing the own image without one opens the file picker', async () => {
  render(DashboardSettings, { dashboard: base, onclose: vi.fn() });
  const click = vi.spyOn(fileInput(), 'click');
  await fireEvent.click(screen.getByRole('radio', { name: 'Eigenes Bild' }));
  expect(click).toHaveBeenCalled();
  // Not chosen until an image is there.
  expect((screen.getByRole('radio', { name: 'Kein Hintergrund' }) as HTMLInputElement).checked).toBe(true);
});

test('an image kept behind a preset can be chosen again without a new upload', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, {
    dashboard: { ...base, background: { kind: 'preset', preset: 'ocean', has_image: true, url: IMAGE_URL } },
    onclose
  });
  expect((screen.getByRole('radio', { name: 'Ozean' }) as HTMLInputElement).checked).toBe(true);
  expect(document.querySelector('img.image-preview')?.getAttribute('src')).toBe(IMAGE_URL);
  const click = vi.spyOn(fileInput(), 'click');
  await fireEvent.click(screen.getByRole('radio', { name: 'Eigenes Bild' }));
  expect(click).not.toHaveBeenCalled();
  expect((screen.getByRole('radio', { name: 'Eigenes Bild' }) as HTMLInputElement).checked).toBe(true);
  expect((screen.getByRole('slider', { name: 'Abdunkeln' }) as HTMLInputElement).value).toBe('40');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onclose).toHaveBeenCalledWith(true));
  const patch = calls.find((c) => c.method === 'PATCH')!;
  expect(JSON.parse(String(patch.body)).background).toEqual({ kind: 'image', dim: 40 });
  expect(calls.some((c) => c.method === 'PUT')).toBe(false);
});

test('icon names are normalised; an unknown icon is refused inline without saving', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: base, onclose });
  const iconField = screen.getByLabelText('Symbol') as HTMLInputElement;
  const navField = screen.getByLabelText('Navigationssymbol') as HTMLInputElement;
  await fireEvent.input(navField, { target: { value: 'haus' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(navField.getAttribute('aria-invalid')).toBe('true');
  expect(document.getElementById(navField.getAttribute('aria-describedby')!)?.textContent).toContain('Unbekanntes Symbol');
  expect(iconField.getAttribute('aria-invalid')).toBeNull();
  expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
  expect(onclose).not.toHaveBeenCalled();

  await fireEvent.input(navField, { target: { value: 'Sofa' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onclose).toHaveBeenCalledWith(true));
  const body = JSON.parse(String(calls.find((c) => c.method === 'PATCH')!.body));
  expect(body.icon).toBe('mdi:home'); // the stored "home" is fixed on the way
  expect(body.nav_icon).toBe('mdi:sofa');
  // Suggestions for the fields come from the known names.
  expect(iconField.list?.querySelector('option[value="home"]')).not.toBeNull();
});

test('an unknown icon the dashboard already had is kept while unchanged', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: { ...base, icon: 'mdi:alt-und-unbekannt' }, onclose });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onclose).toHaveBeenCalledWith(true));
  expect(JSON.parse(String(calls.find((c) => c.method === 'PATCH')!.body)).icon).toBe('mdi:alt-und-unbekannt');
});

test('a whitespace-only name is refused inline without saving', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: base, onclose });
  const nameField = screen.getByLabelText('Name') as HTMLInputElement;
  await fireEvent.input(nameField, { target: { value: '   ' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(nameField.getAttribute('aria-invalid')).toBe('true');
  expect(document.getElementById(nameField.getAttribute('aria-describedby')!)?.textContent).toBe('Bitte einen Namen angeben.');
  expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
  expect(onclose).not.toHaveBeenCalled();
});

test('save and cancel sit in the dialog footer', () => {
  render(DashboardSettings, { dashboard: base, onclose: vi.fn() });
  const foot = document.querySelector('.dialog .foot')!;
  expect(within(foot as HTMLElement).getByRole('button', { name: 'Speichern' }).getAttribute('type')).toBe('submit');
  expect(within(foot as HTMLElement).getByRole('button', { name: 'Abbrechen' })).toBeTruthy();
});

test('the fill-gaps switch is on by default, shows its hint and is saved with the PATCH', async () => {
  const onclose = vi.fn();
  render(DashboardSettings, { dashboard: base, onclose });
  const sw = screen.getByRole('checkbox', { name: 'Platz auffüllen' }) as HTMLInputElement;
  expect(sw.checked).toBe(true);
  expect(screen.getByText(/Jedes Widget bleibt genau dort, wo es gespeichert ist/)).toBeTruthy();
  await fireEvent.click(sw);
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onclose).toHaveBeenCalledWith(true));
  const patch = calls.find((c) => c.method === 'PATCH')!;
  expect(JSON.parse(patch.body as string).fill_gaps).toBe(false);
});

test('the fill-gaps switch shows a stored false', () => {
  render(DashboardSettings, { dashboard: { ...base, fill_gaps: false }, onclose: vi.fn() });
  expect((screen.getByRole('checkbox', { name: 'Platz auffüllen' }) as HTMLInputElement).checked).toBe(false);
});
