// Pure helpers of the Matter plugin page (plugins/matter/ui/matter-shared.js).
import { describe, expect, test } from 'vitest';
import { looksLikeCode, normalizeCode, sortNodes, takeoverCandidates, withDeviceNames } from '../../../plugins/matter/ui/matter-shared.js';

describe('sortNodes', () => {
  const nodes = [
    { node_id: '3', name: 'b', reachable: true },
    { node_id: '10', name: 'A', reachable: false },
    { node_id: '2', name: 'a', reachable: true }
  ];
  const ids = (l: { node_id: string }[]) => l.map((n) => n.node_id);
  test('by name (case-insensitive, then node ID) is the default', () => {
    expect(ids(sortNodes(nodes))).toEqual(['2', '10', '3']);
    expect(ids(sortNodes(nodes, 'name', 'desc'))).toEqual(['3', '10', '2']);
  });
  test('reachable: not responding first, ties by name', () => {
    expect(ids(sortNodes(nodes, 'reachable'))).toEqual(['10', '2', '3']);
    expect(ids(sortNodes(nodes, 'reachable', 'desc'))).toEqual(['2', '3', '10']);
  });
});

describe('codes', () => {
  test('normalize and check', () => {
    expect(normalizeCode(' 3497-011 2332 ')).toBe('34970112332');
    expect(normalizeCode('3497–011‐2332')).toBe('34970112332');
    expect(normalizeCode('1234-5678-9012-3456-7890-1')).toBe('123456789012345678901');
    expect(normalizeCode('mt:-24J0AFN00KA0648G00')).toBe('MT:-24J0AFN00KA0648G00');
    expect(looksLikeCode('34970112332')).toBe(true);
    expect(looksLikeCode('123456789012345678901')).toBe(true);
    expect(looksLikeCode('MT:-24J0AFN00KA0648G00')).toBe(true);
    expect(looksLikeCode('1234')).toBe(false);
    expect(looksLikeCode('MT:')).toBe(false);
  });
});

describe('takeoverCandidates', () => {
  const hass = (ids: { kind: string; value: string }[]) => ({ plugin_id: 'hass', external_id: 'x', identifiers: ids });
  const devices = [
    // Matter device in HA, not ours yet
    { id: 'd2', name: 'Plug', manufacturer: 'Eve', model: 'Energy', sources: [hass([{ kind: 'matter', value: 'deviceid_1' }, { kind: 'serial', value: 'ABC' }])] },
    // already taken over: our serial
    { id: 'd1', name: 'Lamp', sources: [hass([{ kind: 'matter', value: 'deviceid_2' }, { kind: 'serial', value: 'SN1' }])] },
    // already ours (merged device with a matter source)
    { id: 'd3', name: 'Lock', sources: [hass([{ kind: 'matter', value: 'x' }, { kind: 'serial', value: 'Q' }]), { plugin_id: 'matter', external_id: '5', identifiers: [] }] },
    // not Matter (Zigbee via HA)
    { id: 'd4', name: 'Sensor', sources: [hass([{ kind: 'ieee', value: '00124b' }, { kind: 'serial', value: 'Z' }])] },
    // Matter without serial: cannot be matched
    { id: 'd5', name: 'Odd', sources: [hass([{ kind: 'matter', value: 'y' }])] },
    { id: 'd0', name: 'aqara', sources: [hass([{ kind: 'matter', value: 'z' }, { kind: 'serial', value: 'aq-1' }])] }
  ];
  test('Matter devices from HA whose serial no node has (compared case-insensitively, shown as given), sorted by name', () => {
    expect(takeoverCandidates(devices, ['sn1'])).toEqual([
      { id: 'd0', name: 'aqara', manufacturer: '', model: '', serial: 'aq-1' },
      { id: 'd2', name: 'Plug', manufacturer: 'Eve', model: 'Energy', serial: 'ABC' }
    ]);
  });
});

test('nodes show the name the device has in HomeSphere', () => {
  const nodes = [
    { node_id: '3', name: 'Aqara Door and Window Sensor P2' },
    { node_id: '9', name: 'Unbekannt' }
  ];
  const devices = [
    { name: 'Kühlschrank', sources: [{ plugin_id: 'matter', external_id: '3' }] },
    { name: 'Fremd', sources: [{ plugin_id: 'hass', external_id: '9' }] }
  ];
  expect(withDeviceNames(nodes, devices).map((n: { name: string }) => n.name)).toEqual(['Kühlschrank', 'Unbekannt']);
});
