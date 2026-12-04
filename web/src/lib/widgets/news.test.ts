// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import NewsList from './builtin/NewsList.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { createHost, type HostDeps } from './host';
import { categoryEmojis, newsFields, newsItems, newsStale, safeHttpsLink, truncateText } from './news';

const HEADLINES = [
  { titel: 'Stadtrat beschließt neuen Radweg an der Hauptstraße', link: 'https://example.org/a', quelle: 'Rheinische Post', alter: 'vor 2 Std.', kategorie: 'Monheim', wichtig: true },
  { titel: 'Neues Framework erschienen', link: 'http://example.org/insecure', quelle: 'Heise', alter: '5 Min.', kategorie: 'Tech', wichtig: false },
  { titel: '<img src=x onerror=alert(1)>Fieser Titel', link: 'javascript:alert(1)', quelle: '<b>Quelle</b>', alter: '1 Std.', kategorie: 'Tech' },
  { link: 'https://example.org/ohne-titel' },
  'kein Objekt',
  { titel: 'Vierte', link: 'https://user:pw@example.org/', kategorie: 'Sonst' },
  { titel: 'Fünfte' },
  { titel: 'Sechste' }
];

test('safeHttpsLink: only plain https', () => {
  expect(safeHttpsLink('https://example.org/a?b=1')).toBe('https://example.org/a?b=1');
  for (const bad of ['http://example.org', 'javascript:alert(1)', 'data:text/html,x', '//example.org', '/relative', 'https://u:p@example.org', 'https://exa mple.org', ' https://example.org', '', 5, null, undefined]) {
    expect(safeHttpsLink(bad as never)).toBeUndefined();
  }
});

test('truncateText cuts to the length with an ellipsis; 0 keeps everything', () => {
  expect(truncateText('Kurz', 10)).toBe('Kurz');
  expect(truncateText('Stadtrat beschließt neuen Radweg', 12)).toBe('Stadtrat be…');
  expect([...truncateText('Stadtrat beschließt neuen Radweg', 12)]).toHaveLength(12);
  expect(truncateText('Stadtrat beschließt neuen Radweg', 0)).toBe('Stadtrat beschließt neuen Radweg');
  expect(truncateText('😀😀😀😀😀', 3)).toBe('😀😀…');
});

test('newsFields: defaults, own names, invalid names fall back', () => {
  expect(newsFields({})).toEqual({ title: 'titel', link: 'link', source: 'quelle', age: 'alter', category: 'kategorie', important: 'wichtig' });
  expect(newsFields({ field_title: 'headline', field_link: 'url', field_source: 'a b', field_age: 7 })).toMatchObject({ title: 'headline', link: 'url', source: 'quelle', age: 'alter' });
});

test('categoryEmojis: lower-case keys, incomplete entries ignored', () => {
  const m = categoryEmojis({ categories: [{ name: 'Monheim', emoji: '📍' }, { name: 'Tech', emoji: '💻' }, { name: 'x' }, { emoji: 'y' }, 'z'] });
  expect([...m]).toEqual([['monheim', '📍'], ['tech', '💻']]);
});

test('newsItems: key from the state first, then the attributes; default key schlagzeilen', () => {
  const state = { schlagzeilen: [{ titel: 'Aus dem Zustand' }] };
  const attrs = { schlagzeilen: [{ titel: 'Aus den Attributen' }], andere: [{ titel: 'Andere' }] };
  expect(newsItems(state, attrs, {}).map((i) => i.title)).toEqual(['Aus dem Zustand']);
  expect(newsItems({ value: 'ok' }, attrs, {}).map((i) => i.title)).toEqual(['Aus den Attributen']);
  expect(newsItems({ value: 'ok' }, attrs, { key: 'andere' }).map((i) => i.title)).toEqual(['Andere']);
  expect(newsItems({ value: 'ok' }, attrs, { key: 'fehlt' })).toEqual([]);
  expect(newsItems({ schlagzeilen: 'kein Array' }, {}, {})).toEqual([]);
  expect(newsItems(null, undefined, {})).toEqual([]);
});

test('newsItems: limit, truncation, titles required, emoji by category, important, unsafe links dropped', () => {
  const cfg = { categories: [{ name: 'monheim', emoji: '📍' }, { name: 'Tech', emoji: '💻' }] };
  const items = newsItems({ schlagzeilen: HEADLINES }, {}, cfg);
  expect(items.map((i) => i.title)).toEqual([
    'Stadtrat beschließt neuen Radweg an der Hauptstraße',
    'Neues Framework erschienen',
    '<img src=x onerror=alert(1)>Fieser Titel',
    'Vierte',
    'Fünfte'
  ]);
  expect(items.map((i) => i.link)).toEqual(['https://example.org/a', undefined, undefined, undefined, undefined]);
  expect(items.map((i) => i.emoji)).toEqual(['📍', '💻', '💻', '', '']);
  expect(items.map((i) => i.important)).toEqual([true, false, false, false, false]);
  expect(items[0]).toMatchObject({ source: 'Rheinische Post', age: 'vor 2 Std.', category: 'Monheim' });
  expect(newsItems({ schlagzeilen: HEADLINES }, {}, { max_items: 2 })).toHaveLength(2);
  expect(newsItems({ schlagzeilen: HEADLINES }, {}, { truncate: 20 })[0].title).toBe('Stadtrat beschließt…');
  const own = newsItems({ items: [{ h: 'Eigen', u: 'https://example.org', s: 'S', w: 'ja' }] }, {}, { key: 'items', field_title: 'h', field_link: 'u', field_source: 's', field_important: 'w' });
  expect(own).toEqual([{ title: 'Eigen', link: 'https://example.org/', source: 'S', age: '', category: '', emoji: '', important: true }]);
});

test('newsStale: the configured key, in the state or the attributes', () => {
  expect(newsStale({ veraltet: true }, {}, {})).toBe(true);
  expect(newsStale({}, { veraltet: 'true' }, {})).toBe(true);
  expect(newsStale({ veraltet: false }, {}, {})).toBe(false);
  expect(newsStale({}, {}, {})).toBe(false);
  expect(newsStale({ stale: 1 }, {}, { stale_key: 'stale' })).toBe(true);
});

// ---------------------------------------------------------------- component

function setup(reported: unknown, config: Record<string, unknown> = {}, over: Partial<Capability> = {}, size = { w: 4, h: 3 }) {
  const c: Capability = {
    id: 'c-news', device_id: 'd1', key: 'news', name: 'Wandtafel Nachrichten', type: 'sensor', display_type: 'sensor', security_relevant: false,
    require_pin: false, confirms_state: false, attributes: {}, level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [], ...over
  };
  const device: Device = { id: 'd1', name: 'Wandtafel', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] };
  const bound: BoundCapability[] = [{ cap: c, device }];
  const deps = { states: writable(new Map<string, WsCapState>()), state: () => c.state, run: vi.fn(), openDetails: vi.fn(), openStream: () => null } as unknown as HostDeps;
  const props: WidgetProps = { config, bound, size, formFactor: 'desktop', readOnly: false, host: createHost(bound, deps) };
  return props;
}

beforeEach(() => locale.set('de'));
afterEach(() => cleanup());

test('NewsList renders text only: https links as safe new-tab links, everything else as plain text', () => {
  const { container } = render(NewsList, setup({ value: 'ok', schlagzeilen: HEADLINES }, { categories: [{ name: 'Monheim', emoji: '📍' }] }));
  const links = [...container.querySelectorAll('a')];
  expect(links).toHaveLength(1);
  expect(links[0].getAttribute('href')).toBe('https://example.org/a');
  expect(links[0].getAttribute('target')).toBe('_blank');
  expect(links[0].getAttribute('rel')).toBe('noopener noreferrer');
  expect(links[0].textContent).toBe('Stadtrat beschließt neuen Radweg an der Hauptstraße');
  // data is never interpreted as markup: no element came from it, the text shows literally
  expect(container.querySelector('img')).toBeNull();
  expect(container.querySelector('b')).toBeNull();
  expect(container.textContent).toContain('<img src=x onerror=alert(1)>Fieser Titel');
  expect(container.textContent).toContain('<b>Quelle</b>');
  expect(container.querySelector('[href^="javascript"]')).toBeNull();
  expect(container.querySelector('[href^="http:"]')).toBeNull();
  expect(container.querySelectorAll('li')).toHaveLength(5);
  expect(container.querySelector('.emoji')!.textContent).toBe('📍');
  expect(screen.getByText('Wichtig')).toBeTruthy();
  expect(screen.getByText(/Rheinische Post · vor 2 Std\./)).toBeTruthy();
  expect(screen.getByRole('heading').textContent).toContain('Wandtafel');
});

test('NewsList: options, empty state, stale warning, unavailable', () => {
  const a = render(NewsList, setup({ schlagzeilen: HEADLINES, veraltet: true }, { max_items: 2, truncate: 15, show_source: false, show_age: false }));
  expect(a.container.querySelectorAll('li')).toHaveLength(2);
  expect(screen.getByRole('status').textContent).toContain('veraltet');
  expect(a.container.textContent).not.toContain('Rheinische Post');
  expect(a.container.textContent).toContain('Stadtrat besch…');
  cleanup();
  render(NewsList, setup({ value: 'ok' }));
  expect(screen.getByText('Keine Nachrichten.')).toBeTruthy();
  cleanup();
  const props = setup({ schlagzeilen: HEADLINES });
  props.bound[0].cap.state.availability = 'unavailable';
  render(NewsList, props);
  expect(screen.getByText('Nicht verfügbar')).toBeTruthy();
});
