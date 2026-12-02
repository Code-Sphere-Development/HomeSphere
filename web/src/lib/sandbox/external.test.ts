// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { RATE_MAX, RATE_WINDOW_MS, createExternalOpener, externalTarget, openInNewTab } from './external';
import { parseRequest } from './protocol';

afterEach(() => vi.unstubAllGlobals());

test('externalTarget accepts plain https URLs only', () => {
  expect(externalTarget('https://accounts.spotify.com/authorize?x=1#a')?.hostname).toBe('accounts.spotify.com');
  expect(externalTarget('https://example.com')?.href).toBe('https://example.com/');
  for (const bad of [
    'http://example.com/',
    'javascript:alert(1)',
    'data:text/html,<b>x</b>',
    'file:///etc/passwd',
    '//example.com/x',
    '/relative',
    'https://user:pw@example.com/',
    'https://user@example.com/',
    'https://exa mple.com/',
    'https://example.com/\nfoo',
    'https://example.com\\@evil.com/',
    'https://',
    '',
    `https://example.com/${'a'.repeat(2100)}`,
    42,
    null,
    undefined
  ]) {
    expect(externalTarget(bad), String(bad)).toBeNull();
  }
  // International names come back as punycode: lookalikes show up as what they are.
  expect(externalTarget('https://exаmple.com/')?.hostname).toMatch(/^xn--/);
});

test('openExternal request schema', () => {
  expect(parseRequest({ id: 1, op: 'openExternal', args: { url: 'https://a.example/', gesture: true } })).toHaveProperty('req');
  for (const args of [{ url: 'https://a.example/' }, { url: 5, gesture: true }, { url: 'https://a.example/', gesture: 'yes' }, { url: 'https://a.example/', gesture: true, x: 1 }, { url: 'x'.repeat(2049), gesture: true }]) {
    expect(parseRequest({ id: 1, op: 'openExternal', args })).toEqual({ id: 1, error: 'invalid_args' });
  }
});

function setup(over: { answer?: boolean; userActive?: () => boolean } = {}) {
  let t = 1_000_000;
  const confirm = vi.fn(async (_host: string, _url: string) => over.answer ?? true);
  const open = vi.fn();
  const opener = createExternalOpener({ confirm, open, userActive: over.userActive, now: () => t });
  return { opener, confirm, open, advance: (ms: number) => (t += ms) };
}

test('opens only after confirmation, with the host shown', async () => {
  const { opener, confirm, open } = setup();
  await expect(opener({ url: 'https://accounts.spotify.com/authorize?a=b', gesture: true })).resolves.toEqual({ opened: true });
  expect(confirm).toHaveBeenCalledWith('accounts.spotify.com', 'https://accounts.spotify.com/authorize?a=b');
  expect(open).toHaveBeenCalledWith('https://accounts.spotify.com/authorize?a=b');
});

test('a declined confirmation opens nothing', async () => {
  const { opener, open } = setup({ answer: false });
  await expect(opener({ url: 'https://a.example/', gesture: true })).resolves.toEqual({ opened: false });
  expect(open).not.toHaveBeenCalled();
});

test('invalid URLs and missing gestures never reach the dialog', async () => {
  const { opener, confirm, open } = setup();
  await expect(opener({ url: 'http://a.example/', gesture: true })).rejects.toThrow('invalid_url');
  await expect(opener({ url: 'https://u:p@a.example/', gesture: true })).rejects.toThrow('invalid_url');
  await expect(opener({ url: 'https://a.example/', gesture: false })).rejects.toThrow('gesture_required');
  await expect(opener({ url: 'https://a.example/', gesture: 'true' })).rejects.toThrow('gesture_required');
  expect(confirm).not.toHaveBeenCalled();
  expect(open).not.toHaveBeenCalled();
});

test("the platform's own user activation counts, not only the frame's flag", async () => {
  const { opener, confirm } = setup({ userActive: () => false });
  await expect(opener({ url: 'https://a.example/', gesture: true })).rejects.toThrow('gesture_required');
  expect(confirm).not.toHaveBeenCalled();
});

test('one question at a time, and a rate limit', async () => {
  let release: (ok: boolean) => void = () => {};
  const confirm = vi.fn(() => new Promise<boolean>((r) => (release = r)));
  let t = 0;
  const open = vi.fn();
  const opener = createExternalOpener({ confirm, open, now: () => t });
  const first = opener({ url: 'https://a.example/', gesture: true });
  await expect(opener({ url: 'https://b.example/', gesture: true })).rejects.toThrow('busy');
  release(false);
  await first;

  for (let i = 1; i < RATE_MAX; i++) {
    const p = opener({ url: 'https://a.example/', gesture: true });
    release(false);
    await p;
  }
  await expect(opener({ url: 'https://a.example/', gesture: true })).rejects.toThrow('rate_limited');
  t += RATE_WINDOW_MS;
  const again = opener({ url: 'https://a.example/', gesture: true });
  release(true);
  await expect(again).resolves.toEqual({ opened: true });
});

test('the page opens in a new tab with noopener and noreferrer', () => {
  const win = vi.fn();
  vi.stubGlobal('open', win);
  openInNewTab('https://a.example/');
  expect(win).toHaveBeenCalledWith('https://a.example/', '_blank', 'noopener,noreferrer');
});
