import { request } from './api';
import { t } from './i18n';
import type { Automation } from './automations';
import { HA_IMPORT_PLUGIN } from './admin/sections';
import type { PluginUI } from './plugins';

/*
 * HA migration assistant (Spec TP4 §8). The core reads the Home Assistant
 * automations through the bridge, translates them and creates disabled rules
 * on request (internal/api/haimport_handlers.go, internal/automations/haimport).
 */

/** Whether the Home Assistant bridge is installed and usable: without it nothing of the HA import is shown. */
export const haImportAvailable = (plugins: PluginUI[]) => plugins.some((p) => p.plugin_id === HA_IMPORT_PLUGIN);

export type Translation = 'translatable' | 'partial' | 'untranslatable';

/**
 * Something not translated at a node of the HA configuration: left out ('omit'),
 * making the rule looser than in HA ('loosened': not importable) or worth knowing ('note').
 */
export interface Gap {
  path: string;
  code: string;
  severity: 'omit' | 'loosened' | 'note';
  detail?: string;
}

export interface HAItem {
  id: string;
  entity_id: string;
  alias: string;
  ha_enabled: boolean;
  status: Translation;
  gaps: Gap[];
  /** 'mode': no actions, probably a switch, suggest a mode. */
  suggestion: '' | 'mode';
  /** The rule created from it, '' if not imported yet. */
  imported_rule_id: string;
}

/** Why there is nothing to show: no bridge, not running, or HA did not answer. */
export type Unavailable = 'no_plugin' | 'not_running' | 'unreachable';

/**
 * The empty state for a reason: its text and where to fix it. The bridge
 * (plugin hass) is not built in; without it the way is the marketplace.
 */
export function unavailableInfo(reason: '' | Unavailable): { text: string; href: string; link: string } {
  const r = reason || 'unreachable';
  return r === 'no_plugin'
    ? { text: t('haimport.empty.no_plugin'), href: '/admin/marktplatz/entdecken', link: t('haimport.empty.market') }
    : { text: t(`haimport.empty.${r}`), href: '/admin/marktplatz/installiert?type=plugin', link: t('haimport.empty.plugins') };
}

export interface HAList {
  available: boolean;
  reason: '' | Unavailable;
  automations: HAItem[];
}

export interface ImportResult {
  automation: Automation;
  status: Translation;
  gaps: Gap[];
}

const base = '/admin/ha-import/automations';

export const listHAAutomations = () => request<HAList>('GET', base);
export const importHAAutomation = (haId: string) => request<ImportResult>('POST', `${base}/${encodeURIComponent(haId)}`);

/** The gap codes of the core; every one has a text under haimport.gap. */
export const GAP_CODES = [
  'invalid_config',
  'too_large',
  'too_deep',
  'too_many',
  'unsupported_trigger',
  'unsupported_condition',
  'unsupported_action',
  'unsupported_option',
  'unsupported_service',
  'template',
  'unknown_entity',
  'security_relevant',
  'pin_protected',
  'invalid_value',
  'ignored_data',
  'target_scope',
  'no_trigger',
  'no_actions',
  'validation',
  'disabled_node',
  'ha_start',
  'notify_target',
  'event_name',
  'approximation',
  'source_no_id',
  'source_unavailable',
  'source_bad_id',
  'source_too_large',
  'source_over_budget',
  'cut_after_gap',
  'incomplete_condition',
  'unknown_trigger_id',
  'self_reference',
  'too_many_entities',
  'too_many_gaps'
] as const;

/** The text of a gap; an unknown code (a newer core) shows the code itself. */
export function gapText(g: Gap): string {
  const key = `haimport.gap.${g.code}`;
  const text = t(key, { detail: g.detail ?? '' });
  return text === key ? [g.code, g.detail].filter(Boolean).join(': ') : text.replace(/\s*\(\)/g, '').replace(/:\s*$/, '');
}

/** Gaps by severity; loosened ones come first, then omissions, then notes. */
export function splitGaps(gaps: Gap[]): { loosened: Gap[]; omitted: Gap[]; notes: Gap[] } {
  return {
    loosened: gaps.filter((g) => g.severity === 'loosened'),
    omitted: gaps.filter((g) => g.severity === 'omit'),
    notes: gaps.filter((g) => g.severity === 'note')
  };
}

/** Importable: something can be translated, nothing would loosen the rule, and it has not been imported yet. */
export const canImport = (i: HAItem) => i.status !== 'untranslatable' && i.imported_rule_id === '' && !i.gaps.some((g) => g.severity === 'loosened');

/** The same order the core sends: alias (case-insensitive), then id. */
export function sortItems(items: HAItem[], locale: string): HAItem[] {
  const c = new Intl.Collator(locale, { sensitivity: 'base', numeric: true });
  return [...items].sort((a, b) => c.compare(a.alias, b.alias) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}
