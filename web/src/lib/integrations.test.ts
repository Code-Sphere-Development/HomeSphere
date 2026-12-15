import { beforeEach, expect, test } from 'vitest';
import { locale } from './i18n';
import { integrationResolver } from './integrations';
import type { PluginUI } from './plugins';

const ui = (id: string, name: Record<string, string>, logo_url?: string): PluginUI => ({ plugin_id: id, name, pages: [], actions: [], ...(logo_url ? { logo_url } : {}) });

beforeEach(() => locale.set('de'));

test('the name comes from the plugin list the web holds, in the language of the user', () => {
  const info = integrationResolver([ui('tuya', { de: 'Tuya', en: 'Tuya Smart' }, '/api/v1/plugins/tuya/logo')], [], 'en');
  expect(info('tuya')).toMatchObject({ id: 'tuya', name: 'Tuya Smart', logoUrl: '/api/v1/plugins/tuya/logo' });
});

test('without an entry there the admin plugin list names it', () => {
  const info = integrationResolver([], [{ id: 'petlibro', name: { de: 'Petlibro' }, logo_url: '/api/v1/plugins/petlibro/logo' }], 'de');
  expect(info('petlibro')).toMatchObject({ name: 'Petlibro', logoUrl: '/api/v1/plugins/petlibro/logo' });
});

test('the core\'s own sources have a name, too (HomeSphere App)', () => {
  expect(integrationResolver([], [], 'de')('mobile_app').name).toBe('HomeSphere App');
});

test('the ID is the last resort and has no logo', () => {
  expect(integrationResolver([ui('x', {})], [], 'de')('x')).toMatchObject({ name: 'x', logoUrl: '' });
  expect(integrationResolver([], [], 'de')('unbekannt').name).toBe('unbekannt');
});
