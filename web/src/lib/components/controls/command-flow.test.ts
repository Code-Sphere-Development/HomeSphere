// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Capability } from '$lib/devices';
import { locale } from '$lib/i18n';
import { CommandFlow } from './command-flow.svelte';

function cap(over: Partial<Capability> = {}): Capability {
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: '',
    type: 'switch',
    display_type: 'switch',
    security_relevant: true,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported: {}, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off'],
    ...over
  };
}

let fetchMock: ReturnType<typeof vi.fn>;
beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(
    async () => new Response(JSON.stringify({ pending: false, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

test('a new run() settles the open confirmation of the previous one as cancelled', async () => {
  const c = cap();
  const flow = new CommandFlow(() => c, () => undefined, () => false);
  const first = flow.run('turn_on');
  expect(flow.confirmReq?.name).toBe('turn_on');
  const second = flow.run('turn_off');
  await expect(first).resolves.toBe('cancelled');
  expect(flow.confirmReq?.name).toBe('turn_off');
  flow.confirm();
  await expect(second).resolves.toBe('sent');
  expect(fetchMock).toHaveBeenCalledTimes(1);
});

test('a new run() settles an open PIN request as cancelled', async () => {
  const c = cap({ security_relevant: false, require_pin: true });
  const flow = new CommandFlow(() => c, () => undefined, () => false);
  const first = flow.run('turn_on');
  expect(flow.pinReq?.name).toBe('turn_on');
  const second = flow.run('turn_off');
  await expect(first).resolves.toBe('cancelled');
  expect(flow.pinReq?.name).toBe('turn_off');
  flow.cancelPin();
  await expect(second).resolves.toBe('cancelled');
  expect(fetchMock).not.toHaveBeenCalled();
});

test('dispose() settles open requests as cancelled and sends nothing', async () => {
  const c = cap();
  const flow = new CommandFlow(() => c, () => undefined, () => false);
  const p = flow.run('turn_on');
  flow.dispose();
  await expect(p).resolves.toBe('cancelled');
  expect(flow.confirmReq).toBeNull();
  expect(fetchMock).not.toHaveBeenCalled();
});

test('dispose() during a send opens no PIN dialog afterwards', async () => {
  const c = cap({ security_relevant: false, require_pin: true });
  let answer!: (r: Response) => void;
  fetchMock.mockImplementationOnce(() => new Promise<Response>((r) => (answer = r)));
  const flow = new CommandFlow(() => c, () => undefined, () => false);
  const p = flow.run('turn_on');
  flow.submitPin('1234');
  await Promise.resolve();
  flow.dispose(); // the tile goes away while the request runs
  answer(new Response(JSON.stringify({ error: { code: 'pin_invalid', message: '' } }), { status: 403, headers: { 'Content-Type': 'application/json' } }));
  await expect(p).resolves.toBe('cancelled');
  expect(flow.pinReq).toBeNull();
});
