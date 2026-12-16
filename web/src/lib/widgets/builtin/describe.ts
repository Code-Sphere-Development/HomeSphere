import { reasonText } from '$lib/admin/health';
import { coverMotion, coverWord } from '$lib/coverKinds';
import { bool, field, formatEvent, num, str, type Capability, type CapabilityState } from '$lib/devices';
import { formatDate, formatNumber } from '$lib/i18n';
import { isTimerCap, timerText, timerView } from '../ha-widgets';
import { displayName } from '$lib/text';
import { stripRoom } from '../room-name';

type Translate = (key: string, params?: Record<string, string | number>) => string;

/** How a tile shows a capability: state in words, and whether it is "active" (on, open, unlocked, armed). */
export interface Description {
  /** Always set: the state as text ("An · 60 %", "Offen", "21,5 °C"). */
  text: string;
  /** true: on/open/unlocked/armed (filled tile + symbol); false: off; undefined: not an on/off kind. */
  active: boolean | undefined;
}

/** First letter upper case ("an" → "An"): the state words of the controls start a tile's state line. */
const cap1 = (s: string) => (s ? s[0].toLocaleUpperCase() + s.slice(1) : s);
const pct = (n: number) => `${formatNumber(Math.round(n))} %`;
const label = (t: Translate, prefix: string, key: string) => {
  const k = `${prefix}.${key}`;
  const s = t(k);
  return s === k ? key : s;
};

function onOff(t: Translate, on: boolean | undefined, extra?: number): Description {
  if (on === undefined) return { text: cap1(t('state.unknown')), active: undefined };
  const base = cap1(t(on ? 'state.on' : 'state.off'));
  return { text: on && extra !== undefined ? `${base} · ${pct(extra)}` : base, active: on };
}

function measured(value: unknown, unit: string): string {
  if (typeof value === 'number') return `${formatNumber(value, { maximumFractionDigits: 1 })}${unit ? ` ${unit}` : ''}`;
  return value == null || value === '' ? '–' : String(value);
}

/** The unit of a sensor: from the state, else from the capability. */
export function unitOf(cap: Capability, s: CapabilityState): string {
  return str(s.reported, 'unit') ?? (typeof cap.attributes.unit === 'string' ? cap.attributes.unit : '');
}

/** The state of a capability as tile text. Groups: "3 von 5 an"; a contact group (windows, doors): "Geschlossen" or "2 von 5 offen". */
export function describe(cap: Capability, s: CapabilityState, t: Translate, isGroup = false): Description {
  const r = s.reported;
  if (isGroup && cap.type === 'binary_sensor') {
    const open = num(r, 'on_count');
    const total = num(r, 'member_count');
    if (open !== undefined && total !== undefined && open > 0) return { text: t('controls.group_open_count', { on: open, total }), active: true };
  }
  if (isGroup && cap.type !== 'binary_sensor') {
    const on = num(r, 'on_count');
    const total = num(r, 'member_count');
    if (on !== undefined && total !== undefined) return { text: t('controls.group_count', { on, total }), active: on > 0 };
    return onOff(t, bool(r, 'on'));
  }
  switch (cap.type) {
    case 'switch':
      return onOff(t, bool(r, 'on'));
    case 'light':
      return onOff(t, bool(r, 'on'), num(r, 'brightness'));
    case 'fan':
      return onOff(t, bool(r, 'on'), num(r, 'percentage'));
    case 'media_player': {
      const on = bool(r, 'on');
      const playing = bool(r, 'playing');
      const title = str(r, 'media_title');
      if (on && playing !== undefined) {
        const state = cap1(t(playing ? 'state.playing' : 'state.paused'));
        return { text: title ? `${state} · ${title}` : state, active: true };
      }
      return onOff(t, on);
    }
    case 'text': {
      const v = str(r, 'value');
      return { text: v ? (v.length > 80 ? `${v.slice(0, 80)}…` : v) : '–', active: undefined };
    }
    case 'lock': {
      const locked = bool(r, 'locked');
      if (locked === undefined) return { text: cap1(t('state.unknown')), active: undefined };
      return { text: cap1(t(locked ? 'state.locked' : 'state.unlocked')), active: !locked };
    }
    case 'cover': {
      const p = num(r, 'position');
      const dt = cap.display_type;
      const motion = coverMotion(r);
      if (motion) return { text: coverWord(t, dt, motion === 'opening' ? 'state_opening' : 'state_closing'), active: true };
      if (p === undefined) return { text: cap1(t('state.unknown')), active: undefined };
      if (p <= 0) return { text: coverWord(t, dt, 'state_closed'), active: false };
      if (p >= 100) return { text: coverWord(t, dt, 'state_open'), active: true };
      return { text: coverWord(t, dt, 'state_percent', { percent: formatNumber(Math.round(p)) }), active: true };
    }
    case 'climate': {
      const mode = str(r, 'mode');
      const target = num(r, 'target_temperature');
      const parts = [mode ? (valueLabel(cap, mode, 'mode_labels') ?? label(t, 'climate_modes', mode)) : '', target !== undefined ? `${formatNumber(target)} °C` : ''];
      const text = parts.filter(Boolean).join(' · ');
      return { text: text || cap1(t('state.unknown')), active: mode === undefined ? undefined : mode !== 'off' };
    }
    case 'sensor': {
      const v = field(r, 'value');
      // Text values: the plugin's own label (value_labels, in the system language), else the known translations
      // (air quality "moderate"); the raw value stays what automations compare against.
      if (cap.display_type === 'timestamp') return { text: pointInTime(v), active: undefined };
      if (isTimerCap(cap, r)) {
        const tv = timerView(r, Date.now());
        return { text: timerText(tv, t), active: tv.status === 'active' };
      }
      const text = typeof v === 'string' && v ? valueLabel(cap, v) ?? label(t, 'state_values', v) : measured(v, unitOf(cap, s));
      if (cap.display_type !== 'battery') return { text, active: undefined };
      // Batteries also report a replace hint and their voltage (Matter).
      const volts = num(r, 'voltage');
      const extra = [volts !== undefined ? `${formatNumber(volts, { maximumFractionDigits: 2 })} V` : '', bool(r, 'replace') ? t('health.replace_battery') : ''];
      return { text: [text, ...extra].filter(Boolean).join(' · '), active: undefined };
    }
    case 'number':
      return { text: measured(num(r, 'value'), unitOf(cap, s)), active: undefined };
    case 'select':
{
      const o = str(r, 'option');
      return { text: o ? (valueLabel(cap, o) ?? label(t, 'state_values', o)) : '–', active: undefined };
    }
    case 'binary_sensor': {
      const on = bool(r, 'on');
      const kind = ['door', 'window', 'motion', 'water', 'smoke', 'co', 'connectivity', 'presence'].includes(cap.display_type) ? cap.display_type : 'default';
      if (on === undefined) return { text: cap1(t('state.unknown')), active: undefined };
      return { text: cap1(t(`binary.${kind}.${on ? 'on' : 'off'}`)), active: on };
    }
    case 'event':
      return { text: formatEvent(s, t) || t('events.none'), active: undefined };
    case 'alarm': {
      const mode = str(r, 'mode');
      if (!mode) return { text: cap1(t('state.unknown')), active: undefined };
      return { text: label(t, 'alarm_modes', mode), active: mode !== 'disarmed' };
    }
    case 'vacuum': {
      const state = str(r, 'state');
      return { text: state ? cap1(vacuumStateText(cap, state, t)) : '–', active: undefined };
    }
    case 'button':
      return { text: t('commands.press'), active: undefined };
    case 'camera':
      return { text: t('tile.camera'), active: undefined };
    default:
      return { text: '–', active: undefined };
  }
}

/** Why a capability is unavailable, in words ("" when it gives no reason). Plain text, never HTML. */
export function unavailableReason(s: CapabilityState, t: Translate): string {
  return s.availability_reason ? reasonText(s.availability_reason, t) : '';
}

/**
 * The command a tap on the tile sends, or null when a tap opens the details
 * instead (no simple action, unknown state, or not offered by the server).
 * Locks are confirmed by the command path.
 */
export function primaryAction(cap: Capability, s: CapabilityState, isGroup = false): { name: string } | null {
  const r = s.reported;
  const offered = (name: string) => ((cap.commands ?? []).includes(name) ? { name } : null);
  const onOffAction = (on: boolean | undefined) =>
    on === true ? offered('turn_off') : on === false ? offered('turn_on') : offered('toggle');
  if (isGroup) {
    const count = num(r, 'on_count');
    return onOffAction(count !== undefined ? count > 0 : bool(r, 'on'));
  }
  switch (cap.type) {
    case 'switch':
    case 'light':
    case 'fan':
    case 'media_player':
      return onOffAction(bool(r, 'on'));
    case 'lock': {
      const locked = bool(r, 'locked');
      return locked === true ? offered('unlock') : locked === false ? offered('lock') : null;
    }
    case 'cover': {
      const p = num(r, 'position');
      return p === undefined ? null : p > 0 ? offered('close') : offered('open');
    }
    case 'button':
      return offered('press');
    default:
      return null;
  }
}

/**
 * The name on a tile: the widget's own name if it has one, else the device,
 * plus the capability when the device has another one of the same kind
 * (three motion zones need telling apart, a contact next to a battery not).
 * `room`: the room the tile stands under; it is left out of the device name (display only).
 */
export function tileName(
  b: { cap: Capability; device: { name: string; capabilities: { id?: string; display_type?: string }[] } },
  config?: Record<string, unknown>,
  room = ''
): string {
  const own = typeof config?.name === 'string' ? config.name.trim() : '';
  if (own) return own;
  const name = stripRoom(displayName(b.device.name), room);
  const twin = b.device.capabilities.some((c) => c.id !== b.cap.id && c.display_type === b.cap.display_type);
  return twin && b.cap.name ? `${name} · ${b.cap.name}` : name;
}

/** No commands for this viewer: the widget is read-only or the capability is only visible. */
export function isReadOnly(readOnly: boolean, cap: Capability): boolean {
  return readOnly || cap.level !== 'control';
}

/**
 * The display text a plugin sent for a raw value, or undefined. Plugins send the texts in the system language as an
 * attribute mapping raw value → text: value_labels for text values and select options, mode_labels for climate
 * modes. Only plain string entries count; the raw value stays what commands and automations use.
 */
export function valueLabel(cap: Pick<Capability, 'attributes'>, raw: string, attr: 'value_labels' | 'mode_labels' = 'value_labels'): string | undefined {
  const labels = cap.attributes?.[attr];
  if (!labels || typeof labels !== 'object' || Array.isArray(labels)) return undefined;
  const v = (labels as Record<string, unknown>)[raw];
  return typeof v === 'string' && v.trim() ? v : undefined;
}

/**
 * The state of a vacuum in words: the plugin's text (value_labels, in the system language), else a built-in text
 * for the common states (cleaning, docked …), else the raw identifier.
 */
export function vacuumStateText(cap: Pick<Capability, 'attributes'>, raw: string, t: Translate): string {
  return valueLabel(cap, raw) ?? label(t, 'vacuum_states', raw);
}

/**
 * A point in time (display type timestamp): an RFC 3339 string or epoch milliseconds, shown as date and time in the
 * viewer's time zone and language ("02.12.2026, 00:00"); anything unparsable stays as it is.
 */
export function pointInTime(v: unknown): string {
  if (v === undefined || v === null || v === '') return '–';
  const d = typeof v === 'number' ? new Date(v) : typeof v === 'string' ? new Date(v) : null;
  if (!d || Number.isNaN(d.getTime())) return String(v);
  return formatDate(d);
}

/** Device classes (attributes.device_class) of a media player that show a picture, and those that only play sound. */
const VIDEO_CLASSES = new Set(['tv', 'television', 'monitor', 'projector', 'video', 'streaming', 'set_top_box', 'settop']);
const AUDIO_CLASSES = new Set(['speaker', 'audio', 'receiver', 'soundbar', 'radio', 'music']);

/**
 * What kind of player a media capability is, for its symbol: 'video' (a TV: a
 * video device class, remote keys `send_key`, an app list, video content),
 * 'audio' (a speaker: an audio device class, or it reports an artist/album
 * and nothing says video), or null when nothing tells (the tile keeps its
 * usual symbol).
 */
export function mediaKind(cap: Capability, reported: unknown): 'video' | 'audio' | null {
  const a = cap.attributes ?? {};
  const cls = typeof a.device_class === 'string' ? a.device_class.trim().toLowerCase() : '';
  const content = (str(reported, 'media_content_type') ?? '').toLowerCase();
  if (VIDEO_CLASSES.has(cls) || (cap.commands ?? []).includes('send_key') || Array.isArray(a.media_list) || ['video', 'tvshow', 'movie'].includes(content)) return 'video';
  if (AUDIO_CLASSES.has(cls) || str(reported, 'media_artist') || str(reported, 'media_album') || content === 'music') return 'audio';
  return null;
}
