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

/** Templates whose dashboards are open to every signed-in user by default (mirrors the core's default audience). */
const OPEN_TO_ALL = ['lighting', 'energy', 'media', 'security', 'climate', 'health', 'map'];
export const dashboardOpenToAll = (template: string | null | undefined): boolean => !!template && OPEN_TO_ALL.includes(template);

/**
 * The rule an access list amounts to, as a sentence. openToAll: a default
 * dashboard, open to everyone unless the list has an allow entry (then the
 * list is final); otherwise only the allowed subjects (and admins) get in.
 */
export function effectiveRule(entries: AccessEntry[], users: AdminUser[], roles: Role[], openToAll: boolean): string {
  const names = (allowed: boolean) =>
    entries
      .filter((e) => e.allowed === allowed)
      .map((e) => accessSubjectName(e, users, roles))
      .sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' }))
      .join(', ');
  const allow = names(true);
  const deny = names(false);
  if (allow) return t('admin.dashboards.rule_only', { names: allow });
  if (!openToAll) return t('admin.dashboards.rule_admins');
  return deny ? t('admin.dashboards.rule_all_except', { names: deny }) : t('admin.dashboards.rule_all');
}
