import { mdiAccountCircleOutline, mdiBellOutline, mdiCompassOutline, mdiMonitorCellphone, mdiShieldLockOutline } from '@mdi/js';
import type { HubNode } from '$lib/admin-nav';
import type { TileTone } from '$lib/admin/sections';
import { t } from '$lib/i18n';

/** The pages of the settings (/settings/<id>), in this order. */
export const SETTINGS_SECTIONS: { id: string; key: string; icon: string; tone: TileTone }[] = [
  { id: 'profil', key: 'profile', icon: mdiAccountCircleOutline, tone: '--color-tile-indigo' },
  { id: 'navigation', key: 'navigation', icon: mdiCompassOutline, tone: '--color-tile-teal' },
  { id: 'mitteilungen', key: 'notify', icon: mdiBellOutline, tone: '--color-tile-red' },
  { id: 'endgeraete', key: 'clients', icon: mdiMonitorCellphone, tone: '--color-tile-amber' },
  { id: 'sicherheit', key: 'security', icon: mdiShieldLockOutline, tone: '--color-tile-green' }
];

/** The settings as a list (/settings) of their pages (/settings/<id>, each with a back link to the list). */
export function settingsRoot(): HubNode {
  return {
    id: 'settings',
    href: '/settings',
    label: t('nav.settings'),
    description: '',
    icon: '',
    children: SETTINGS_SECTIONS.map((s) => ({
      id: s.id,
      href: `/settings/${s.id}`,
      label: t(`hub.items.${s.key}`),
      description: t(`hub.desc.${s.key}`),
      icon: s.icon,
      tone: s.tone
    }))
  };
}

/** The section anchors of the former single settings page and the page each part lives on now. */
const LEGACY_ANCHORS: Record<string, string> = {
  's-profile': 'profil',
  's-nav': 'navigation',
  's-notify': 'mitteilungen',
  's-clients': 'endgeraete',
  's-password': 'sicherheit',
  's-pin': 'sicherheit',
  's-totp': 'sicherheit'
};

/** Old links (/settings#s-clients, from when all sections were one page): the page they meant, else null. */
export function legacySettingsPath(hash: string): string | null {
  const anchor = hash.replace(/^#/, '');
  return Object.hasOwn(LEGACY_ANCHORS, anchor) ? `/settings/${LEGACY_ANCHORS[anchor]}` : null;
}
