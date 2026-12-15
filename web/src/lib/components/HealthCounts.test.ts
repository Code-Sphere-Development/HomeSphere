// @vitest-environment happy-dom
import { expect, test } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { HealthReport } from '$lib/health';
import HealthWidget from './HealthWidget.svelte';

// Two unreachable values of one device and one more problem: the list has two rows, so the summary says two.
const report: HealthReport = {
  status: 'problem',
  checked_at: null,
  problems: [
    { kind: 'unavailable', severity: 'problem', capability_id: 'c1', device_id: 'd1', plugin_id: 'tuya', since: '2026-12-09T10:00:00Z' },
    { kind: 'unavailable', severity: 'problem', capability_id: 'c2', device_id: 'd1', plugin_id: 'tuya', since: '2026-12-09T10:01:00Z' },
    { kind: 'plugin_down', severity: 'problem', plugin_id: 'zigbee', since: '2026-12-05T10:00:00Z' }
  ]
};

test('the summary counts the rows of the list, not the single reports', () => {
  locale.set('de');
  const { container } = render(HealthWidget, { kind: 'summary', report, devices: [] });
  expect(container.textContent).toContain('2 Meldungen');
  expect(container.textContent).not.toContain('3 Meldungen');
});

test('the list shows exactly that many rows', () => {
  locale.set('de');
  render(HealthWidget, { kind: 'list', report, devices: [] });
  expect(screen.getAllByRole('listitem')).toHaveLength(2);
});
