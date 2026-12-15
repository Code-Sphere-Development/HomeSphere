// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { problemKey } from '$lib/admin/health';
import Page from './+page.svelte';

const problem = (user: string) => ({
  kind: 'admin_without_2fa',
  severity: 'warning',
  since: '2026-11-20T08:00:00Z',
  detail: { user_id: user, username: user }
});

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('two administrators without 2FA get distinct keys', () => {
  expect(problemKey(problem('u1') as never)).not.toBe(problemKey(problem('u2') as never));
});

test('the health page lists both problems with the user as subject (no duplicate-key crash)', async () => {
  const body: Record<string, unknown> = {
    '/api/v1/health': { status: 'warning', checked_at: null, problems: [problem('anna'), problem('ben')] },
    '/api/v1/admin/devices': { devices: [] },
    '/api/v1/admin/areas': { areas: [] }
  };
  vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(body[url] ?? {}), { status: 200 })));
  render(Page);
  await waitFor(() => expect(screen.getByText(/^anna/)).toBeTruthy());
  expect(screen.getByText(/^ben/)).toBeTruthy();
});
