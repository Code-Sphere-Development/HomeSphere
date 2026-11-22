import { getContext, setContext } from 'svelte';
import { listRoles, listUsers, type Role } from '$lib/admin/types';
import { request } from '$lib/api';
import { loadDevices } from '$lib/devices';
import { capRefs, type CapRef, type Issue, type SummaryRefs } from '$lib/automations';

export interface ModeRef {
  id: string;
  name: string;
  kind: 'switch' | 'select';
  options: string[];
}
export interface PersonRef {
  id: string;
  name: string;
}
export interface UserRef {
  id: string;
  display_name: string;
  is_admin: boolean;
}

/** What the editors of one rule share: the things a rule can refer to, who is editing and the findings of validation. */
export class EditorEnv {
  caps = $state<CapRef[]>([]);
  modes = $state<ModeRef[]>([]);
  persons = $state<PersonRef[]>([]);
  users = $state<UserRef[]>([]);
  roles = $state<Role[]>([]);
  issues = $state<Issue[]>([]);
  /** The person editing is an administrator (allow_security, platform health kinds). */
  isAdmin = $state(false);
  /** The rule's owner is an administrator: only then may it react to platform problems. */
  ownerIsAdmin = $state(true);
  /** The rule may command security relevant capabilities. */
  allowSecurity = $state(false);

  /** Loads what rules refer to (devices, modes, persons, users, roles); throws on a failed request. */
  async load(): Promise<void> {
    const [devices, modes, persons, users, roles] = await Promise.all([
      loadDevices(),
      request<{ modes: ModeRef[] }>('GET', '/admin/modes'),
      request<{ persons: PersonRef[] }>('GET', '/admin/persons'),
      listUsers(),
      listRoles()
    ]);
    this.caps = capRefs(devices);
    this.modes = modes.modes;
    this.persons = persons.persons;
    this.users = users;
    this.roles = roles;
  }

  cap = (id: unknown): CapRef | undefined => (typeof id === 'string' ? this.caps.find((c) => c.id === id) : undefined);

  get refs(): SummaryRefs {
    return {
      cap: (id) => this.cap(id),
      mode: (id) => this.modes.find((m) => m.id === id)?.name,
      person: (id) => this.persons.find((p) => p.id === id)?.name,
      user: (id) => this.users.find((u) => u.id === id)?.display_name,
      role: (id) => this.roles.find((r) => r.id === id)?.name
    };
  }
}

const KEY = Symbol('automation-editor');
export const setEnv = (e: EditorEnv) => setContext(KEY, e);
export const getEnv = (): EditorEnv => getContext<EditorEnv>(KEY) ?? new EditorEnv();
