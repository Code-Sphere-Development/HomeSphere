// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { ApiError } from '../api';
import { createBridge, type Bridge, type BridgeHandlers } from './bridge';
import { MAX_MESSAGE, MAX_RATE, OVERLOAD_RELOAD_MS, navigateTarget, parseRequest } from './protocol';

const open: { bridge: Bridge; frame: MessagePort }[] = [];

afterEach(() => {
  for (const { bridge, frame } of open.splice(0)) {
    bridge.close();
    frame.close();
  }
});

/** A bridge on one end of a channel; the test is the frame on the other. */
function setup(handlers: BridgeHandlers, opts: Parameters<typeof createBridge>[2] = {}) {
  const ch = new MessageChannel();
  const bridge = createBridge(ch.port1, handlers, opts);
  const received: unknown[] = [];
  ch.port2.onmessage = (ev) => received.push(ev.data);
  open.push({ bridge, frame: ch.port2 });
  return { bridge, frame: ch.port2, received };
}

/** Waits until n answers arrived (or fails after a while). */
async function answers(received: unknown[], n: number) {
  await vi.waitFor(() => expect(received.length).toBeGreaterThanOrEqual(n), { timeout: 1000, interval: 5 });
  return received;
}

const settle = () => new Promise((r) => setTimeout(r, 30));

test('bridge rejects unknown op', async () => {
  const command = vi.fn();
  const { frame, received } = setup({ command });
  frame.postMessage({ id: 1, op: 'fetch', args: { url: '/api/v1/me' } });
  frame.postMessage({ id: 2, op: 'command', args: { capId: 'a', name: 'on', extra: 1 } });
  frame.postMessage({ id: 3, op: 'resize', args: { height: 10 } });
  await answers(received, 3);
  expect(received).toEqual([
    { id: 1, ok: false, error: 'unknown_op' },
    { id: 2, ok: false, error: 'invalid_args' },
    // A known op without a handler (pages only) is refused for a widget.
    { id: 3, ok: false, error: 'unsupported_op' }
  ]);
  expect(command).not.toHaveBeenCalled();
});

test('bridge rejects oversized message', async () => {
  const error = vi.fn();
  const { frame, received } = setup({ error });
  frame.postMessage({ id: 7, op: 'error', args: { message: 'x'.repeat(MAX_MESSAGE) } });
  await answers(received, 1);
  expect(received).toEqual([{ id: 7, ok: false, error: 'too_large' }]);
  expect(error).not.toHaveBeenCalled();
});

test('bridge drops over rate and signals overload', async () => {
  let now = 1_000_000;
  const onOverload = vi.fn();
  const ready = vi.fn(() => null);
  const { frame, received } = setup({ ready }, { now: () => now, onOverload });
  for (let i = 0; i < MAX_RATE + 10; i++) frame.postMessage({ id: i, op: 'ready', args: {} });
  await answers(received, MAX_RATE);
  await settle();
  // The excess of the second is dropped without an answer.
  expect(received).toHaveLength(MAX_RATE);
  expect(ready).toHaveBeenCalledTimes(MAX_RATE);
  expect(onOverload).not.toHaveBeenCalled();

  // Overloaded second after second: after OVERLOAD_RELOAD_MS the frame is reloaded (once).
  for (let s = 1; s <= OVERLOAD_RELOAD_MS / 1000 + 1; s++) {
    now += 1000;
    for (let i = 0; i < MAX_RATE + 5; i++) frame.postMessage({ id: 1000 * s + i, op: 'ready', args: {} });
    await settle();
  }
  expect(onOverload).toHaveBeenCalledTimes(1);
});

test('bridge forgives a burst after a calm second', async () => {
  let now = 0;
  const onOverload = vi.fn();
  const { frame } = setup({ ready: () => null }, { now: () => now, onOverload });
  for (let s = 0; s < 10; s++) {
    // Every other second calm: never a sustained overload.
    const n = s % 2 === 0 ? MAX_RATE + 5 : 1;
    for (let i = 0; i < n; i++) frame.postMessage({ id: i, op: 'ready', args: {} });
    await settle();
    now += 1000;
  }
  expect(onOverload).not.toHaveBeenCalled();
});

test('bridge ignores window messages', async () => {
  const command = vi.fn(async () => {});
  const { received } = setup({ command });
  // Forged messages on the app's window (what code in the frame can post
  // to its parent) reach no handler: the bridge listens only on its port.
  window.dispatchEvent(new MessageEvent('message', { data: { id: 1, op: 'command', args: { capId: 'a', name: 'turn_on' } } }));
  window.postMessage({ id: 2, op: 'command', args: { capId: 'a', name: 'turn_on' } }, '*');
  await settle();
  expect(command).not.toHaveBeenCalled();
  expect(received).toEqual([]);
});

test('bridge command uses host and maps errors', async () => {
  const command = vi.fn(async (args: Record<string, unknown>) => {
    if (args.capId !== 'a') throw new Error('not_allowed');
  });
  const history = vi.fn(() => {
    throw 'no Error object';
  });
  const { frame, received } = setup({ command, history });
  frame.postMessage({ id: 1, op: 'command', args: { capId: 'a', name: 'turn_on', args: { level: 3 } } });
  frame.postMessage({ id: 2, op: 'command', args: { capId: 'foreign', name: 'turn_on' } });
  frame.postMessage({ id: 3, op: 'history', args: { capId: 'a', range: '24h' } });
  await answers(received, 3);
  expect(command).toHaveBeenNthCalledWith(1, { capId: 'a', name: 'turn_on', args: { level: 3 } });
  expect(received).toContainEqual({ id: 1, ok: true, result: null });
  expect(received).toContainEqual({ id: 2, ok: false, error: 'not_allowed' });
  expect(received).toContainEqual({ id: 3, ok: false, error: 'failed' });
});

test('bridge pushes to the frame and stops after close', async () => {
  const { bridge, frame, received } = setup({ ready: () => null });
  bridge.push('theme', { vars: { '--color-bg': '#fff' }, scheme: 'light' });
  await answers(received, 1);
  expect(received[0]).toEqual({ push: 'theme', data: { vars: { '--color-bg': '#fff' }, scheme: 'light' } });
  bridge.close();
  frame.postMessage({ id: 9, op: 'ready', args: {} });
  await settle();
  expect(received).toHaveLength(1);
});

test('parseRequest checks the request shape', () => {
  expect(parseRequest(null)).toEqual({ id: null, error: 'invalid_message' });
  expect(parseRequest({ id: -1, op: 'ready' })).toEqual({ id: null, error: 'invalid_message' });
  expect(parseRequest({ id: 1, op: 'ready', args: {}, more: 1 })).toEqual({ id: 1, error: 'invalid_message' });
  expect(parseRequest({ id: 1, op: 'ready' })).toEqual({ req: { id: 1, op: 'ready', args: {} } });
  expect(parseRequest({ id: 1, op: 'history', args: { capId: 'a', range: '1y' } })).toEqual({ id: 1, error: 'invalid_args' });
  expect(parseRequest({ id: 1, op: 'resize', args: { height: Infinity } })).toEqual({ id: 1, error: 'invalid_args' });
});

test('navigate stays below the own plugin', () => {
  const origin = 'https://home.example';
  for (const path of ['//evil.example/x', '/\\evil.example', '/p/x/../../admin', '/p/y/page', '/p/x', '/p/x/%2e%2e/admin', 'https://evil/p/x/', '/p/x/a\nb']) {
    expect(navigateTarget(path, 'x', origin), path).toBeNull();
  }
  // Protocol-relative and backslash paths are refused at the bridge already.
  for (const path of ['//evil.example/x', '/\\evil.example', 'https://evil/p/x/']) {
    expect(parseRequest({ id: 1, op: 'navigate', args: { path } }), path).toEqual({ id: 1, error: 'invalid_args' });
  }
  expect(navigateTarget('/p/x/settings?tab=2#a', 'x', origin)).toBe('/p/x/settings?tab=2#a');
  expect(navigateTarget('/p/x/sub/../other', 'x', origin)).toBe('/p/x/other');
});

test('parseRequest accepts own argument names only, no inherited ones', () => {
  for (const name of ['toString', 'constructor', 'hasOwnProperty', '__proto__']) {
    // JSON.parse makes "__proto__" an own key, as a structured clone would.
    const args = JSON.parse(`{"capId":"a","${name}":1}`);
    expect(parseRequest({ id: 1, op: 'state', args }), name).toEqual({ id: 1, error: 'invalid_args' });
  }
  expect(parseRequest({ id: 1, op: 'ready', args: JSON.parse('{"toString":"x"}') })).toEqual({ id: 1, error: 'invalid_args' });
  // A required field only inherited from the prototype is missing.
  const inherited = Object.create({ capId: 'a' });
  expect(parseRequest({ id: 1, op: 'state', args: inherited })).toEqual({ id: 1, error: 'invalid_args' });
});

test('bridge hands the code of an ApiError to the frame, nothing else of it', async () => {
  const pluginAction = vi.fn(async () => {
    throw new ApiError('plugin_login_failed', 502, 'the plugin refused the request', 'secret_class');
  });
  const { frame, received } = setup({ pluginAction });
  frame.postMessage({ id: 1, op: 'pluginAction', args: { action: 'login' } });
  await answers(received, 1);
  expect(received).toEqual([{ id: 1, ok: false, error: 'the plugin refused the request', code: 'plugin_login_failed' }]);
});

test('bridge sends no code for a plain Error or an invalid code', async () => {
  const pluginAction = vi.fn(async (args: Record<string, unknown>) => {
    if (args.action === 'plain') throw new Error('boom');
    if (args.action === 'upper') throw new ApiError('Bad Code', 400, 'x');
    if (args.action === 'long') throw new ApiError('a'.repeat(65), 400, 'x');
    throw new ApiError('', 400, 'x');
  });
  const { frame, received } = setup({ pluginAction });
  for (const [i, action] of ['plain', 'upper', 'long', 'empty'].entries()) {
    frame.postMessage({ id: i + 1, op: 'pluginAction', args: { action } });
  }
  await answers(received, 4);
  for (const r of received as Record<string, unknown>[]) expect(r).not.toHaveProperty('code');
  expect(received).toContainEqual({ id: 1, ok: false, error: 'boom' });
});
