// @vitest-environment happy-dom
import { expect, test } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { mdiPuzzleOutline } from '@mdi/js';
import { safeLogoUrl } from '$lib/plugin-logo';
import PluginLogo from './PluginLogo.svelte';

test('only the core logo route is accepted as a logo URL', () => {
  expect(safeLogoUrl('/api/v1/plugins/zigbee/logo')).toBe('/api/v1/plugins/zigbee/logo');
  for (const bad of [
    '',
    undefined,
    'https://evil.example/api/v1/plugins/x/logo',
    '//evil.example/api/v1/plugins/x/logo',
    '/api/v1/plugins/x/logo?x=1',
    '/api/v1/plugins/../x/logo',
    '/api/v1/plugins/x/assets/ui/a.svg',
    'javascript:alert(1)',
    'data:image/svg+xml,<svg/>'
  ]) {
    expect(safeLogoUrl(bad)).toBe('');
  }
});

test('a logo is shown as <img>; without one the symbol stays', () => {
  const { container, unmount } = render(PluginLogo, { logoUrl: '/api/v1/plugins/zigbee/logo', fallback: mdiPuzzleOutline, alt: 'Zigbee' });
  expect(screen.getByRole('img', { name: 'Zigbee' }).getAttribute('src')).toBe('/api/v1/plugins/zigbee/logo');
  expect(container.querySelector('svg')).toBeNull();
  unmount();
  const r = render(PluginLogo, { fallback: mdiPuzzleOutline });
  expect(r.container.querySelector('img')).toBeNull();
  expect(r.container.querySelector('svg')).not.toBeNull();
});

test('a logo that fails to load falls back to the symbol', async () => {
  const { container } = render(PluginLogo, { logoUrl: '/api/v1/plugins/zigbee/logo', fallback: mdiPuzzleOutline });
  await fireEvent.error(container.querySelector('img')!);
  expect(container.querySelector('img')).toBeNull();
  expect(container.querySelector('svg')).not.toBeNull();
});

test('a foreign logo URL is never loaded', () => {
  const { container } = render(PluginLogo, { logoUrl: 'https://evil.example/x.svg', fallback: mdiPuzzleOutline });
  expect(container.querySelector('img')).toBeNull();
});
