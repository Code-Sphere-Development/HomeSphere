import { mdiCellphoneMarker } from '@mdi/js';

/**
 * Device sources the core keeps itself (no plugin behind them): they have no
 * settings page, but their devices belong in the Integrationen tab like any
 * other integration's. The ID is the source ID of the device registry.
 */
export interface BuiltinIntegration {
  id: string;
  /** i18n key of the name. */
  name: string;
  icon: string;
}

export const BUILTIN_INTEGRATIONS: BuiltinIntegration[] = [{ id: 'mobile_app', name: 'hub.integration_mobile_app', icon: mdiCellphoneMarker }];

export const builtinIntegration = (id: string) => BUILTIN_INTEGRATIONS.find((b) => b.id === id);
