// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { render } from '@testing-library/svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);

import Geraete from './+page.svelte';
import Integrationen from '../integrationen/+page.svelte';

beforeEach(() => nav.goto.mockClear());

test('old bookmarks lead to the tabs of "Geräte & Dienste"', () => {
  render(Geraete);
  expect(nav.goto).toHaveBeenCalledWith('/admin/devices', { replaceState: true });
  render(Integrationen);
  expect(nav.goto).toHaveBeenLastCalledWith('/admin/geraete-dienste/integrationen', { replaceState: true });
});
