// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { render } from '@testing-library/svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);
const state = vi.hoisted(() => ({ page: { params: { source: 'my src', type: 'widget', id: 'clock' } } }));
vi.mock('$app/state', () => state);

import Market from './+page.svelte';
import Installed from './installed/+page.svelte';
import Sources from './sources/+page.svelte';
import Package from './[source]/[type]/[id]/+page.svelte';
import Plugins from '../plugins/+page.svelte';
import Widgets from '../widgets/+page.svelte';
import Marktplatz from '../marktplatz/+page.svelte';

beforeEach(() => nav.goto.mockClear());

test('old marketplace, plugin and widget addresses lead to the tabs of the Marktplatz', () => {
  window.history.pushState({}, '', '/admin/market?type=plugin');
  render(Market);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/marktplatz/entdecken?type=plugin', { replace: true });
  render(Installed);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/marktplatz/installiert', { replace: true });
  render(Sources);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/marktplatz/quellen', { replace: true });
  render(Plugins);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/marktplatz/installiert?type=plugin', { replace: true });
  render(Widgets);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/marktplatz/installiert?type=widget', { replace: true });
  render(Marktplatz);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/marktplatz/installiert', { replace: true });
});

test('an old package address keeps its source, type and ID', () => {
  render(Package);
  expect(nav.goto).toHaveBeenCalledWith('/admin/marktplatz/entdecken/my%20src/widget/clock', { replace: true });
});
