// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { render, waitFor } from '@testing-library/svelte';
import type { WidgetHost } from '$lib/widgets/contract';
import { INIT_TYPE } from '$lib/sandbox/protocol';
import SandboxFrame from './SandboxFrame.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));
vi.mock('$lib/api', async (orig) => ({
  ...(await orig<typeof import('$lib/api')>()),
  request: vi.fn(async () => ({ token: 'tok', base_url: '/sandbox/tok/', expires_at: new Date(Date.now() + 3_600_000).toISOString() }))
}));

afterEach(() => vi.clearAllMocks());

/**
 * Renders into a detached element: the test DOM cannot load the frame's
 * page, so the iframe is never connected; its load is played by the test.
 */
function renderDetached(props: Record<string, unknown>) {
  const target = document.createElement('div');
  render(SandboxFrame, { target, props: props as never });
  return { container: target };
}

const host = {
  state: vi.fn(() => ({ availability: 'available' })),
  subscribe: vi.fn(() => () => {}),
  command: vi.fn(async () => {}),
  history: vi.fn(async () => []),
  snapshotUrl: vi.fn(() => '/x'),
  stream: vi.fn(() => null),
  openDetails: vi.fn(),
  t: (k: string) => k,
  locale: 'de'
} as unknown as WidgetHost;

const widgetProps = {
  config: {},
  bound: [{ cap: { id: 'a' }, device: { id: 'd' } }],
  size: { w: 2, h: 1 },
  formFactor: 'desktop',
  readOnly: false
} as never;

test('SandboxFrame sets sandbox=allow-scripts without allow-same-origin', async () => {
  const api = await import('$lib/api');
  const onError = vi.fn();
  const { container } = renderDetached({
    kind: 'widget',
    origin: 'package:probe',
    script: 'widget.js',
    element: 'x-probe-widget',
    widgetType: 'x-probe',
    capabilityIds: ['a'],
    widgetProps,
    host,
    onError
  });
  const frame = await waitFor(() => {
    const f = container.querySelector('iframe');
    expect(f).not.toBeNull();
    return f!;
  });
  expect(frame.getAttribute('sandbox')).toBe('allow-scripts');
  expect(frame.getAttribute('sandbox')).not.toContain('allow-same-origin');
  expect(frame.getAttribute('referrerpolicy')).toBe('no-referrer');
  expect(frame.getAttribute('src')).toBe('/sandbox/tok/frame.html');
  expect(api.request).toHaveBeenCalledWith('POST', '/sandbox/tokens', {
    kind: 'widget',
    origin: 'package:probe',
    widget_type: 'x-probe',
    capability_ids: ['a']
  });

  // On load the port goes to exactly this frame's window, with the init data.
  const post = vi.fn();
  Object.defineProperty(frame, 'contentWindow', { value: { postMessage: post } });
  frame.dispatchEvent(new Event('load'));
  expect(post).toHaveBeenCalledTimes(1);
  const [msg, target, transfer] = post.mock.calls[0] as unknown as [Record<string, unknown>, string, MessagePort[]];
  expect(msg).toMatchObject({ type: INIT_TYPE, kind: 'widget', script: 'widget.js', element: 'x-probe-widget' });
  expect(target).toBe('*');
  expect(transfer).toHaveLength(1);
  // (The port of the channel: not compared by class, Node's and the DOM's differ.)
  expect(typeof transfer[0].postMessage).toBe('function');
  // The bound capabilities' states are forwarded.
  expect(host.subscribe).toHaveBeenCalledWith(['a'], expect.any(Function));

  // A second load (the frame navigated itself) gets no port.
  frame.dispatchEvent(new Event('load'));
  expect(post).toHaveBeenCalledTimes(1);
  expect(onError).toHaveBeenCalledWith('frame navigated');
  transfer[0].close();
});

test('SandboxFrame asks a page token for its plugin page', async () => {
  const api = await import('$lib/api');
  const { container } = renderDetached({
    kind: 'page',
    origin: 'plugin:shop',
    page: 'main',
    script: 'ui/page.js',
    element: 'shop-page',
    onError: vi.fn()
  });
  await waitFor(() => expect(container.querySelector('iframe')).not.toBeNull());
  expect(api.request).toHaveBeenCalledWith('POST', '/sandbox/tokens', { kind: 'page', origin: 'plugin:shop', page: 'main' });
});
