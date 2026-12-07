import { expect, test, vi } from 'vitest';
import { createReporter, MAX_REPORTS } from './errorReporter';
import { formatEntryText, sourceName, type LogEntry } from './admin/applog';

test('reporter sends each message once per page load', () => {
  const send = vi.fn();
  const report = createReporter(send);
  expect(report('boom', 'stack', '/x', 'UA')).toBe(true);
  expect(report('boom')).toBe(false);
  expect(report('  boom  ')).toBe(false);
  expect(report('other')).toBe(true);
  expect(report('   ')).toBe(false);
  expect(send).toHaveBeenCalledTimes(2);
  expect(send.mock.calls[0][0]).toEqual({ message: 'boom', stack: 'stack', url: '/x', user_agent: 'UA' });
});

test('reporter stops after the limit', () => {
  const send = vi.fn();
  const report = createReporter(send);
  for (let i = 0; i < MAX_REPORTS + 5; i++) report(`error ${i}`);
  expect(send).toHaveBeenCalledTimes(MAX_REPORTS);
});

test('reporter caps field sizes and never throws or rejects', async () => {
  const send = vi.fn(() => {
    throw new Error('send failed');
  });
  const report = createReporter(send);
  expect(() => report('m'.repeat(5000), 's'.repeat(9000), 'u'.repeat(900), 'a'.repeat(900))).not.toThrow();
  expect(send).toHaveBeenCalledOnce();
  const sent = (send.mock.calls[0] as unknown as [{ message: string; stack: string; url: string; user_agent: string }])[0];
  expect([sent.message.length, sent.stack.length, sent.url.length, sent.user_agent.length]).toEqual([1000, 4000, 500, 300]);
  const rejecting = createReporter(() => Promise.reject(new Error('x')));
  expect(() => rejecting('y')).not.toThrow();
  await new Promise((r) => setTimeout(r, 0)); // no unhandled rejection
});

const entry: LogEntry = {
  id: 1,
  first_ts: '2026-12-07T10:00:00.000000000Z',
  last_ts: '2026-12-07T10:05:00.000000000Z',
  level: 'error',
  source: 'plugin',
  plugin_id: 'hue',
  message: 'bridge down',
  attrs: { err: 'boom' },
  count: 3
};

test('copy text holds time, level, source, message, count and attrs', () => {
  const text = formatEntryText(entry);
  expect(text).toContain('Time: 2026-12-07T10:05:00.000000000Z');
  expect(text).toContain('Level: error');
  expect(text).toContain('Source: plugin hue');
  expect(text).toContain('Count: 3');
  expect(text).toContain('Message: bridge down');
  expect(text).toContain('"err": "boom"');
  const web = formatEntryText({ ...entry, source: 'web', plugin_id: '', attrs: null });
  expect(web).toContain('Attrs: {}');
  expect(web).toContain('unverified');
  expect(text).not.toContain('unverified');
});

test('source name is the plugin ID for plugins', () => {
  expect(sourceName(entry, () => 'x')).toBe('hue');
  expect(sourceName({ source: 'core', plugin_id: '' }, (s) => s.toUpperCase())).toBe('CORE');
});
