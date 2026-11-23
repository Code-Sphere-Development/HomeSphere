import { mdiAccountCircleOutline, mdiBellOutline, mdiCompassOutline, mdiMonitorCellphone, mdiShieldLockOutline } from '@mdi/js';
import type { HubGroup } from '$lib/admin-nav';
import { t } from '$lib/i18n';

/** The pages of the settings (/settings/<id>), in this order. */
export const SETTINGS_SECTIONS = [
  { id: 'profil', key: 'profile', icon: mdiAccountCircleOutline },
  { id: 'navigation', key: 'navigation', icon: mdiCompassOutline },
  { id: 'mitteilungen', key: 'notify', icon: mdiBellOutline },
  { id: 'endgeraete', key: 'clients', icon: mdiMonitorCellphone },
  { id: 'sicherheit', key: 'security', icon: mdiShieldLockOutline }
] as const;

/** The settings as the one (unheaded) group of their section navigation. */
export function settingsGroups(): HubGroup[] {
  return [
    {
      id: 'settings',
      label: '',
      items: SETTINGS_SECTIONS.map((s) => ({
        href: `/settings/${s.id}`,
        label: t(`hub.items.${s.key}`),
        description: t(`hub.desc.${s.key}`),
        icon: s.icon
      }))
    }
  ];
}

/** Old links (/settings#endgeraete, from when all sections were one page): the page they meant, else null. */
export function legacySettingsPath(hash: string): string | null {
  const id = hash.replace(/^#/, '');
  return SETTINGS_SECTIONS.some((s) => s.id === id) ? `/settings/${id}` : null;
}
