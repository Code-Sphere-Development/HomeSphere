import { expect, test } from 'vitest';
import type { Capability, Device } from '$lib/devices';
import specs from './builtin-specs.json';
import { detailHistory, historyOffIds } from './detail-history';

function device(id: string, capIds: string[], area = 'a1'): Device {
  return {
    id,
    name: id,
    area: { id: area, name: area, position: 0 },
    manufacturer: '',
    model: '',
    category: '',
    is_group: false,
    capabilities: capIds.map((c) => ({ id: c, device_id: id, level: 'view', attributes: {}, commands: [] }) as unknown as Capability)
  };
}

test('detail_history: an unless explicitly false (also without config)', () => {
  expect(detailHistory(undefined)).toBe(true);
  expect(detailHistory(null)).toBe(true);
  expect(detailHistory({})).toBe(true);
  expect(detailHistory({ detail_history: true })).toBe(true);
  expect(detailHistory({ detail_history: false })).toBe(false);
  expect(detailHistory('x')).toBe(true);
});

test('historyOffIds: Fähigkeiten von Widgets mit ausgeschalteter Option, per Fähigkeit, Gerät und Raum', () => {
  const devices = [device('d1', ['c1', 'c2']), device('d2', ['c3'], 'a2')];
  expect([...historyOffIds([{ capability_id: 'c1', config: { detail_history: false } }, { capability_id: 'c2', config: {} }], devices)]).toEqual(['c1']);
  expect([...historyOffIds([{ device_id: 'd1', config: { detail_history: false } }], devices)].sort()).toEqual(['c1', 'c2']);
  expect([...historyOffIds([{ area_id: 'a2', config: { detail_history: false } }], devices)]).toEqual(['c3']);
  expect(historyOffIds([{ capability_id: 'c1' }], devices).size).toBe(0);
});

test('die Option steht bei Kachel, Wert, Info-Wert und Geräte-Werten, Standard an', () => {
  for (const type of ['tile', 'value', 'info_value', 'device_values']) {
    const spec = specs.find((s) => s.type === type) as unknown as { config_schema: { properties: Record<string, { type: string; default: boolean; title: string }> } };
    const p = spec.config_schema.properties.detail_history;
    expect(p.type, type).toBe('boolean');
    expect(p.default, type).toBe(true);
    expect(p.title).toBe('editor.config.detail_history');
  }
});
