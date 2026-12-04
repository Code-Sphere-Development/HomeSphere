// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import MyPresence from './MyPresence.svelte';

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
let body: unknown;

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal('fetch', vi.fn(async () => json(body)));
});
afterEach(() => vi.unstubAllGlobals());

test('shows the state and the devices by name, automatic ones marked', async () => {
  body = {
    configured: true,
    present: false,
    uncertain: true,
    debounce_seconds: 180,
    sources: [
      { capability_id: 'b', name: 'iPhone / Anwesenheit', auto: true },
      { capability_id: 'a', name: 'Flur / Präsenz', auto: false }
    ]
  };
  render(MyPresence);
  await screen.findByText('Flur / Präsenz');
  expect([...document.querySelectorAll('li')].map((e) => e.textContent?.replace(/\s+/g, ' ').trim())).toEqual(['Flur / Präsenz', 'iPhone / Anwesenheit automatisch']);
  expect(screen.getByText('Abwesend (unsicher)')).toBeTruthy();
});

test('says so without devices', async () => {
  body = { configured: false, present: false, uncertain: false, debounce_seconds: 180, sources: [] };
  render(MyPresence);
  await screen.findByText('Noch keine Geräte zugeordnet.');
});
