import type { Capability } from './devices';
import { t } from './i18n';
import { isTimerCap } from './widgets/ha-widgets';
import { stateValue, type VisibleIf } from './visibility';

/** One choosable value of a visibility condition: what is stored and how it reads. */
export interface ValueOption {
  value: string;
  label: string;
}

/** How the value of a condition is entered for a capability. */
export type ValueInput = { kind: 'choices'; options: ValueOption[] } | { kind: 'number'; unit: string } | { kind: 'text' };

/** A one click condition for a capability ("only while the timer runs"). */
export interface VisibilityPreset {
  id: string;
  label: string;
  op: VisibleIf['op'];
  value: string;
}

const TIMER_STATES = ['active', 'paused', 'idle'] as const;
const WORDS = ['door', 'window', 'motion', 'presence', 'water', 'smoke', 'co', 'connectivity'];

/** A timer: the helper timer (select with idle/active/paused) or a sensor reporting those states. */
export function isTimerCapability(cap: Capability): boolean {
  if (cap.type === 'select') {
    const o = cap.attributes?.options;
    return Array.isArray(o) && ['idle', 'active', 'paused'].every((s) => o.includes(s));
  }
  return isTimerCap(cap, cap.state?.reported);
}

const timerOptions = (): ValueOption[] => TIMER_STATES.map((s) => ({ value: s, label: t(`editor.visibility.words.timer.${s}`) }));

/** The words of an on/off capability ("on"/"off" are what the condition compares). */
function onOff(cap: Capability): ValueOption[] | undefined {
  switch (cap.type) {
    case 'switch':
    case 'light':
      return [
        { value: 'on', label: t('editor.visibility.words.on') },
        { value: 'off', label: t('editor.visibility.words.off') }
      ];
    case 'binary_sensor': {
      const k = WORDS.includes(cap.display_type) ? cap.display_type : '';
      return [
        { value: 'on', label: k ? t(`editor.visibility.words.${k}.on`) : t('editor.visibility.words.on') },
        { value: 'off', label: k ? t(`editor.visibility.words.${k}.off`) : t('editor.visibility.words.off') }
      ];
    }
    case 'lock':
      return [
        { value: 'locked', label: t('editor.visibility.words.locked') },
        { value: 'unlocked', label: t('editor.visibility.words.unlocked') }
      ];
  }
  return undefined;
}

/** The input for the value of a condition on `cap` (text when nothing is known about it). */
export function valueInput(cap: Capability | undefined): ValueInput {
  if (!cap) return { kind: 'text' };
  if (isTimerCapability(cap)) return { kind: 'choices', options: timerOptions() };
  const words = onOff(cap);
  if (words) return { kind: 'choices', options: words };
  if (cap.type === 'select') {
    const o = cap.attributes?.options;
    if (Array.isArray(o) && o.length > 0 && o.every((x) => typeof x === 'string')) return { kind: 'choices', options: (o as string[]).map((x) => ({ value: x, label: x })) };
  }
  // A number: a number capability, or a sensor that reports one (a sensor of text, e.g. "home", stays free text).
  const unit = typeof cap.attributes?.unit === 'string' ? cap.attributes.unit : '';
  if (cap.type === 'number' || (cap.type === 'sensor' && (typeof stateValue(cap.state?.reported) === 'number' || unit !== ''))) {
    return { kind: 'number', unit };
  }
  return { kind: 'text' };
}

/** The one click conditions for a chip bound to `cap`: only where one state clearly is the active one. */
export function presetsFor(cap: Capability | undefined): VisibilityPreset[] {
  if (!cap) return [];
  if (isTimerCapability(cap)) {
    return [
      { id: 'timer_running', label: t('editor.visibility.preset.timer_running'), op: 'eq', value: 'active' },
      { id: 'timer_busy', label: t('editor.visibility.preset.timer_busy'), op: 'ne', value: 'idle' }
    ];
  }
  const opts = onOff(cap);
  if (!opts) return [];
  if (cap.type === 'lock') return [{ id: 'unlocked', label: t('editor.visibility.preset.when', { state: opts[1].label }), op: 'eq', value: 'unlocked' }];
  return [{ id: 'on', label: t('editor.visibility.preset.when', { state: opts[0].label }), op: 'eq', value: 'on' }];
}
