// @vitest-environment node
import { readFileSync } from 'node:fs';
import { describe, expect, test } from 'vitest';
import de from './i18n/de.json';
import en from './i18n/en.json';
import { PROBLEM_KINDS, problemAction } from './healthKinds';

// The Go files that declare health problem kinds (the const blocks hold nothing else).
const GO_FILES = [
  'health/devices.go',
  'health/platform.go',
  'automations/problems.go',
  'automations/flapping.go',
  'automations/override.go',
  'notify/apns/service.go',
  'notify/telegram/service.go',
  'calendar/problems.go',
  'devices/types.go'
];

function goKinds(): string[] {
  const out: string[] = [];
  for (const f of GO_FILES) {
    const src = readFileSync(new URL(`../../../internal/${f}`, import.meta.url), 'utf8');
    for (const m of src.matchAll(/^\s*(?:const\s+)?(Kind\w+|HealthCommandUnconfirmed)\s+(?:\w+\s+)?=\s*"([a-z0-9_]+)"/gm)) out.push(m[2]);
  }
  return out;
}

describe('problem kinds', () => {
  const kinds = goKinds();

  test('the Go constants were found', () => {
    expect(kinds.length).toBeGreaterThan(30);
    expect(kinds).toContain('mqtt_broker_down');
    expect(kinds).toContain('command_unconfirmed');
  });

  test('every kind of the core has an entry (explanation, button, page), so a new kind shows up here', () => {
    expect(kinds.filter((k) => !(k in PROBLEM_KINDS))).toEqual([]);
  });

  test('the table names no kind the core does not raise', () => {
    expect(Object.keys(PROBLEM_KINDS).filter((k) => !kinds.includes(k))).toEqual([]);
  });

  for (const [lang, msgs] of [
    ['de', de],
    ['en', en]
  ] as const) {
    test(`every kind has a name and an explanation, every button a text (${lang})`, () => {
      const h = msgs.health as unknown as { kinds: Record<string, string>; explain: Record<string, string>; action: Record<string, string> };
      for (const [kind, info] of Object.entries(PROBLEM_KINDS)) {
        expect(h.kinds[kind], `kinds.${kind}`).toBeTruthy();
        expect(h.explain[kind], `explain.${kind}`).toBeTruthy();
        expect(h.action[info.action], `action.${info.action}`).toBeTruthy();
      }
    });
  }
});

describe('problemAction', () => {
  test('device problems lead to the device, plugin problems to the plugin', () => {
    expect(problemAction({ kind: 'battery_low', device_id: 'd 1' })).toEqual({ href: '/admin/devices/d%201', action: 'open_device' });
    expect(problemAction({ kind: 'plugin_down', plugin_id: 'zigbee' })).toEqual({ href: '/admin/plugins/zigbee', action: 'check_plugin' });
    expect(problemAction({ kind: 'plugin_down' })?.href).toBe('/admin/plugins');
  });

  test('the broker and backups have their own pages', () => {
    expect(problemAction({ kind: 'mqtt_broker_down' })?.href).toBe('/admin/mqtt');
    expect(problemAction({ kind: 'backup_failed' })?.href).toBe('/admin/backup');
  });

  test('an administrator without 2FA: the own account goes to the security settings, others to the user', () => {
    const p = { kind: 'admin_without_2fa', detail: { user_id: 'u2' } };
    expect(problemAction(p, { userId: 'u2' })?.href).toBe('/settings/sicherheit');
    expect(problemAction(p, { userId: 'u1' })?.href).toBe('/admin/users/u2');
    expect(problemAction({ kind: 'admin_without_2fa' })?.href).toBe('/admin/users');
  });

  test('one named automation opens that rule, several the list', () => {
    expect(problemAction({ kind: 'automation_failing', detail: { automation_ids: ['a1'] } })?.href).toBe('/admin/automations/a1');
    expect(problemAction({ kind: 'automation_failing', detail: { automation_ids: ['a1', 'a2'] } })?.href).toBe('/admin/automations');
  });

  test('an unknown kind has no button', () => {
    expect(problemAction({ kind: 'something_new' })).toBeNull();
    expect(problemAction({ kind: 'constructor' })).toBeNull();
  });
});
