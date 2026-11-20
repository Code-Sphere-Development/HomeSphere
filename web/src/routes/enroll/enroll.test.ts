// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Enroll from './+page.svelte';

vi.mock('qrcode', () => ({ default: { toCanvas: vi.fn(async () => {}) } }));

afterEach(() => vi.unstubAllGlobals());

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

test('recovery codes stay visible until the session refresh succeeded', async () => {
  locale.set('de');
  let stateFails = true;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.endsWith('/me/totp/begin')) return json({ secret: 'SECRET', otpauth_url: 'otpauth://x' });
      if (url.endsWith('/me/totp/confirm')) return json({ recovery_codes: ['aaaa-bbbb', 'cccc-dddd'] });
      if (url.endsWith('/auth/state')) {
        if (stateFails) throw new TypeError('offline');
        return json({ setup_required: false, authenticated: true, mfa_pending: false, totp_enrollment_required: false });
      }
      return json({}, 404);
    })
  );
  render(Enroll);
  await screen.findByText('SECRET');
  await fireEvent.input(screen.getByLabelText('Code aus der App'), { target: { value: '123456' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await screen.findByText('aaaa-bbbb');

  await fireEvent.click(screen.getByRole('button', { name: 'Ich habe die Codes gesichert' }));
  await screen.findByText('Keine Verbindung zum Server.');
  expect(screen.getByText('aaaa-bbbb')).toBeTruthy();

  stateFails = false;
  await fireEvent.click(screen.getByRole('button', { name: 'Ich habe die Codes gesichert' }));
  await vi.waitFor(() => expect(screen.queryByText('aaaa-bbbb')).toBeNull());
});
