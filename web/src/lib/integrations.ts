import { builtinIntegration } from './builtin-integrations';
import { t } from './i18n';
import { appIcons } from './icons';
import { localized, type LocalizedText, type PluginUI } from './plugins';

/** What the lists show of an integration (the plugin or core source behind a device). */
export interface IntegrationInfo {
  id: string;
  /** The name of its manifest in the language of the user; the ID only if nothing names it. */
  name: string;
  /** The brand logo route of the core ('' = none): show it through PluginLogo only. */
  logoUrl: string;
  /** The symbol shown without a logo. */
  icon: string;
}

/** The part of GET /admin/plugins the lists use. */
export interface AdminPluginName {
  id: string;
  name: LocalizedText;
  logo_url?: string;
}

/**
 * Resolves the ID of a device source to what is shown: the plugin's name
 * from the plugin list the web already holds (`GET /plugins`), else from the
 * admin plugin list, else the core's own sources (the HomeSphere app), else
 * the ID. Sorting and filtering use `name`.
 */
export function integrationResolver(uis: PluginUI[], admin: AdminPluginName[], lang: string): (id: string) => IntegrationInfo {
  return (id) => {
    const ui = uis.find((p) => p.plugin_id === id);
    const adm = admin.find((p) => p.id === id);
    const builtin = builtinIntegration(id);
    return {
      id,
      name: localized(ui?.name, lang) || localized(adm?.name, lang) || (builtin ? t(builtin.name) : '') || id,
      logoUrl: ui?.logo_url || adm?.logo_url || '',
      icon: builtin?.icon ?? appIcons.plugin
    };
  };
}
