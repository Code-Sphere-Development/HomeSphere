import { t } from '$lib/i18n';
import type { AdminUser, Role } from './types';

export interface AccessEntry {
  user_id?: string;
  role_id?: string;
  allowed: boolean;
}

/** Display name of an access entry's subject: a user by name, a role as "Rolle: x". */
export function accessSubjectName(e: Pick<AccessEntry, 'user_id' | 'role_id'>, users: AdminUser[], roles: Role[]): string {
  return e.user_id
    ? (users.find((u) => u.id === e.user_id)?.display_name ?? e.user_id)
    : t('admin.effective.role', { name: roles.find((r) => r.id === e.role_id)?.name ?? e.role_id ?? '' });
}
