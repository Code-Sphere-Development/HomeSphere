// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import SupervisorSection from './SupervisorSection.svelte';

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const err = (status: number, code: string) => json({ error: { code, message: code } }, status);

const catalog = [
  { id: 'uptime-kuma', name: 'Uptime Kuma', description: { de: 'Überwachung', en: 'Monitoring' }, icon: '', image: 'x', web_port: 3001, memory_mb: 200 },
  { id: 'grafana', name: 'Grafana', description: { de: 'Dashboards', en: 'Dashboards' }, icon: '', image: 'y', web_port: 3000, memory_mb: 300 }
];

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('without a supervisor (503) the section shows the hint and no catalog', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => err(503, 'supervisor_unavailable')));
  render(SupervisorSection, {});
  await waitFor(() => expect(screen.getByText(/Installieren ist nicht verfügbar/)).toBeTruthy());
  expect(screen.getByText(/docs\/betrieb\.md/)).toBeTruthy();
  expect(screen.queryByText('Katalog')).toBeNull();
});

test('catalog cards are sorted by name', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) =>
      url.endsWith('/admin/supervisor') ? json({ available: true, status: { docker: true }, catalog }) : json({ apps: [] })
    )
  );
  render(SupervisorSection, {});
  await waitFor(() => expect(screen.getByText('Grafana')).toBeTruthy());
  const names = screen.getAllByRole('listitem').map((li) => li.querySelector('strong')?.textContent);
  expect(names).toEqual(['Grafana', 'Uptime Kuma']);
});

test('an install job shows its step, polls until done, then reloads both lists', async () => {
  let installedCalls = 0;
  let polls = 0;
  const onchange = vi.fn();
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
      if (url.endsWith('/admin/supervisor/apps') && init?.method === 'POST') return json({ job_id: 'j1' }, 202);
      if (url.endsWith('/admin/supervisor/apps')) {
        installedCalls++;
        return json({ apps: installedCalls > 1 ? [{ catalog_id: 'grafana', name: 'Grafana', state: 'running', image: 'y', host_port: 8001, update_available: false }] : [] });
      }
      if (url.endsWith('/admin/supervisor/jobs/j1')) {
        polls++;
        return json(polls < 3 ? { id: 'j1', state: 'running', step: 'pulling' } : { id: 'j1', state: 'done' });
      }
      return json({}, 404);
    })
  );
  render(SupervisorSection, { onchange, pollMs: 5 });
  await waitFor(() => expect(screen.getAllByText('Installieren').length).toBeGreaterThan(1));
  await fireEvent.click(screen.getAllByRole('button', { name: 'Installieren' })[0]); // Grafana (sorted first)
  await waitFor(() => expect(screen.getByText('Läuft: pulling')).toBeTruthy());
  await waitFor(() => expect(onchange).toHaveBeenCalledTimes(1));
  expect(polls).toBe(3); // stopped polling at done
  expect(installedCalls).toBe(2); // initial load + reload after the job
  expect(screen.queryByText(/Läuft: /)).toBeNull();
  expect(screen.getByText('Installiert')).toBeTruthy();
});

test('a failed job shows its error', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
      if (url.endsWith('/admin/supervisor/apps') && init?.method === 'POST') return json({ job_id: 'j2' }, 202);
      if (url.endsWith('/admin/supervisor/apps')) return json({ apps: [] });
      if (url.endsWith('/jobs/j2')) return json({ id: 'j2', state: 'failed', error: 'pull failed' });
      return json({}, 404);
    })
  );
  render(SupervisorSection, { pollMs: 5 });
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'Installieren' }).length).toBe(2));
  await fireEvent.click(screen.getAllByRole('button', { name: 'Installieren' })[0]);
  await waitFor(() => expect(screen.getByText(/pull failed/)).toBeTruthy());
});

test('remove asks about the data (unchecked) and sends delete_data', async () => {
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') {
        urls.push(url);
        return json({ removed: true });
      }
      if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
      return json({ apps: [{ catalog_id: 'grafana', name: 'Grafana', state: 'running', image: 'y', host_port: 8001, update_available: true }] });
    })
  );
  render(SupervisorSection, { pollMs: 5 });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Weitere Aktionen: Grafana' })).toBeTruthy());
  expect(screen.getByText('Update verfügbar')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Weitere Aktionen: Grafana' }));
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Entfernen' }));
  const box = screen.getByLabelText('Daten auch löschen') as HTMLInputElement;
  expect(box.checked).toBe(false);
  expect(screen.getByText(/Docker-Volumes erhalten/)).toBeTruthy();
  await fireEvent.click(screen.getAllByText('Entfernen').at(-1)!);
  await waitFor(() => expect(urls).toEqual(['/api/v1/admin/supervisor/apps/grafana?delete_data=false']));
});

test('logs are shown as plain text, never as HTML', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.includes('/logs')) return json({ lines: ['<img src=x onerror=alert(1)>', 'second'] });
      if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
      return json({ apps: [{ catalog_id: 'grafana', name: 'Grafana', state: 'running', image: 'y', host_port: 8001, update_available: false }] });
    })
  );
  const { baseElement } = render(SupervisorSection, {});
  await waitFor(() => expect(screen.getByRole('button', { name: 'Weitere Aktionen: Grafana' })).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: 'Weitere Aktionen: Grafana' }));
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Protokoll' }));
  await waitFor(() => expect(baseElement.querySelector('pre')?.textContent).toContain('<img src=x'));
  expect(baseElement.querySelector('pre img')).toBeNull();
  expect(baseElement.querySelector('pre')!.textContent).toBe('<img src=x onerror=alert(1)>\nsecond');
});

const grafana = { catalog_id: 'grafana', name: 'Grafana', state: 'running', image: 'y', host_port: 8001, update_available: false };

test('unmounting mid-job stops polling, reload and onchange', async () => {
  let fetches = 0;
  const onchange = vi.fn();
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      fetches++;
      if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
      if (url.endsWith('/admin/supervisor/apps') && init?.method === 'POST') return json({ job_id: 'j1' }, 202);
      if (url.endsWith('/admin/supervisor/apps')) return json({ apps: [] });
      return json({ id: 'j1', state: 'running', step: 'pulling' });
    })
  );
  const { unmount } = render(SupervisorSection, { onchange, pollMs: 5 });
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'Installieren' }).length).toBe(2));
  await fireEvent.click(screen.getAllByRole('button', { name: 'Installieren' })[0]);
  await waitFor(() => expect(screen.getByText('Läuft: pulling')).toBeTruthy());
  unmount();
  await new Promise((r) => setTimeout(r, 20)); // let an in-flight poll finish
  const after = fetches;
  await new Promise((r) => setTimeout(r, 60));
  expect(fetches).toBe(after);
  expect(onchange).not.toHaveBeenCalled();
});

test('an app that is updating after a page reload is refreshed every 2 s; onchange once when it ends; nothing after unmount', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    let listCalls = 0;
    const onchange = vi.fn();
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
        listCalls++;
        return json({ apps: [{ ...grafana, updating: listCalls < 3 }] });
      })
    );
    const { unmount } = render(SupervisorSection, { onchange });
    await waitFor(() => expect(listCalls).toBe(1));
    await vi.advanceTimersByTimeAsync(2100);
    expect(listCalls).toBe(2);
    expect(onchange).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(2100);
    expect(listCalls).toBe(3); // not updating any more
    expect(onchange).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(6000);
    expect(listCalls).toBe(3);
    unmount();
  } finally {
    vi.useRealTimers();
  }
});

test('after unmount no refresh happens, even while the app is still updating', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    let listCalls = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
        listCalls++;
        return json({ apps: [{ ...grafana, updating: true }] });
      })
    );
    const { unmount } = render(SupervisorSection, {});
    await waitFor(() => expect(listCalls).toBe(1));
    unmount();
    await vi.advanceTimersByTimeAsync(10000);
    expect(listCalls).toBe(1);
  } finally {
    vi.useRealTimers();
  }
});

test('unmounting before the initial load resolves creates no interval', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    let listCalls = 0;
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        await gate;
        if (url.endsWith('/admin/supervisor')) return json({ available: true, status: { docker: true }, catalog });
        listCalls++;
        return json({ apps: [{ ...grafana, updating: true }] });
      })
    );
    const { unmount } = render(SupervisorSection, {});
    unmount();
    release();
    await vi.advanceTimersByTimeAsync(10000);
    expect(listCalls).toBeLessThanOrEqual(1); // at most the load already in flight
    const settled = listCalls;
    await vi.advanceTimersByTimeAsync(10000);
    expect(listCalls).toBe(settled);
    expect(vi.getTimerCount()).toBe(0);
  } finally {
    vi.useRealTimers();
  }
});
