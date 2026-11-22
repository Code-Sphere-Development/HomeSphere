// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { AdminUser, Role } from '$lib/admin/types';
import AccessEditor from './AccessEditor.svelte';

const users = [{ id: 'u1', username: 'anna', display_name: 'Anna' }] as AdminUser[];
const roles = [{ id: 'r1', name: 'Familie', require_2fa: false }] as Role[];

beforeEach(() => locale.set('de'));

function setup(entries: { user_id?: string; role_id?: string; allowed: boolean }[] = []) {
  const onsave = vi.fn();
  render(AccessEditor, { entries, users, roles, onsave });
  return onsave;
}
const subjects = () => screen.queryAllByRole('listitem').map((li) => li.querySelector('span')?.textContent);
// happy-dom does not know :checked on options, which Svelte's select binding reads.
const choose = async (select: HTMLSelectElement, value: string) => {
  const orig = select.querySelector.bind(select);
  select.querySelector = ((q: string) => (q === ':checked' ? [...select.options].find((o) => o.value === value) : orig(q))) as typeof select.querySelector;
  await fireEvent.change(select, { target: { value } });
};
const pick = async (value: string, allowed = 'true') => {
  const [subject, decision] = screen.getAllByRole('combobox') as HTMLSelectElement[];
  await choose(subject, value);
  await choose(decision, allowed);
};

test('add a user and a role entry, save sends both', async () => {
  const onsave = setup();
  await pick('user:u1');
  await fireEvent.click(screen.getByText('Hinzufügen'));
  await pick('role:r1', 'false');
  await fireEvent.click(screen.getByText('Hinzufügen'));
  expect(subjects()).toEqual(['Anna', 'Rolle Familie']);
  await fireEvent.click(screen.getByText('Speichern'));
  expect(onsave).toHaveBeenCalledWith([
    { user_id: 'u1', allowed: true },
    { role_id: 'r1', allowed: false }
  ]);
});

test('adding the same subject again replaces its entry', async () => {
  const onsave = setup([{ user_id: 'u1', allowed: true }]);
  await pick('user:u1', 'false');
  await fireEvent.click(screen.getByText('Hinzufügen'));
  await fireEvent.click(screen.getByText('Speichern'));
  expect(onsave).toHaveBeenCalledWith([{ user_id: 'u1', allowed: false }]);
});

test('remove an entry; users are named, roles marked as roles, the hint says a user beats roles', async () => {
  const onsave = setup([
    { user_id: 'u1', allowed: false },
    { role_id: 'r1', allowed: true }
  ]);
  expect(subjects()).toEqual(['Anna', 'Rolle Familie']);
  expect(screen.getByText(/Eintrag für einen Benutzer hat Vorrang vor Rollen/)).toBeTruthy();
  await fireEvent.click(screen.getAllByText('Löschen')[0]);
  expect(subjects()).toEqual(['Rolle Familie']);
  await fireEvent.click(screen.getByText('Speichern'));
  expect(onsave).toHaveBeenCalledWith([{ role_id: 'r1', allowed: true }]);
});

test('unknown subjects show their id; the passed list is not mutated', async () => {
  const entries = [{ user_id: 'gone', allowed: true }];
  const onsave = vi.fn();
  render(AccessEditor, { entries, users, roles, onsave });
  expect(subjects()).toEqual(['gone']);
  await fireEvent.click(screen.getByText('Löschen'));
  expect(entries).toHaveLength(1);
});

test('entries list users first, then roles, each by name; the subject options are sorted by name', () => {
  const many = [
    { id: 'u2', username: 'zora', display_name: 'Zora' },
    { id: 'u1', username: 'anna', display_name: 'anna' }
  ] as AdminUser[];
  const rs = [
    { id: 'r2', name: 'Zeta', require_2fa: false },
    { id: 'r1', name: 'Alpha', require_2fa: false }
  ] as Role[];
  render(AccessEditor, {
    entries: [
      { role_id: 'r2', allowed: true },
      { user_id: 'u2', allowed: true },
      { role_id: 'r1', allowed: false },
      { user_id: 'u1', allowed: true }
    ],
    users: many,
    roles: rs,
    onsave: vi.fn()
  });
  expect(subjects()).toEqual(['anna', 'Zora', 'Rolle Alpha', 'Rolle Zeta']);
  const [subject] = screen.getAllByRole('combobox') as HTMLSelectElement[];
  expect([...subject.options].map((o) => o.value)).toEqual(['', 'user:u1', 'user:u2', 'role:r1', 'role:r2']);
});

test('deleting from the sorted list removes the right entry', async () => {
  const onsave = vi.fn();
  render(AccessEditor, {
    entries: [
      { role_id: 'r1', allowed: true },
      { user_id: 'u1', allowed: false }
    ],
    users,
    roles,
    onsave
  });
  expect(subjects()).toEqual(['Anna', 'Rolle Familie']);
  await fireEvent.click(screen.getAllByText('Löschen')[0]);
  await fireEvent.click(screen.getByText('Speichern'));
  expect(onsave).toHaveBeenCalledWith([{ role_id: 'r1', allowed: true }]);
});
