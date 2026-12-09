import { mdiDownload, mdiFlash, mdiGauge, mdiSpeedometer, mdiThermometer, mdiTimerOutline, mdiUpload, mdiWeatherCloudyAlert } from '@mdi/js';
import { bool, str, type Capability, type CapabilityState } from '$lib/devices';
import { iconPath, namedIcon } from '$lib/icons';
import { conditionOf, isWeatherCap } from './home-data';
import { weatherIcon } from './weather-icons';

const norm = (s: unknown): string => (typeof s === 'string' ? s.trim().toLowerCase() : '');

/**
 * The symbol of an info chip, by precedence: (a) the configured `icon`, (b) the
 * icon the capability itself carries (attributes.icon), (c) derived from the
 * capability: weather by condition, bit/s family (download/upload by name),
 * ms, W; a plain sensor by unit (°C thermometer, else gauge); else the display type's icon
 * (battery, temperature, humidity ...).
 */
export function infoValueIcon(cap: Capability, state: CapabilityState | undefined, configIcon?: unknown): string {
  const configured = namedIcon(typeof configIcon === 'string' ? configIcon : null);
  if (configured) return configured;
  const own = namedIcon(typeof cap.attributes?.icon === 'string' ? cap.attributes.icon : null);
  if (own) return own;

  if (isWeatherCap(cap)) {
    return state ? weatherIcon(conditionOf(str(state.reported, 'value')), bool(state.reported, 'is_day') !== false) : mdiWeatherCloudyAlert;
  }
  const unit = norm(str(state?.reported ?? {}, 'unit') ?? cap.attributes?.unit).replace(/\s+/g, '');
  const name = `${norm(cap.key)} ${norm(cap.name)}`;
  if (/^[kmgt]?(bit|b)\/s$/.test(unit) || /^[kmgt]?bps$/.test(unit)) {
    if (/download|downstream|\brx\b/.test(name)) return mdiDownload;
    if (/upload|upstream|\btx\b/.test(name)) return mdiUpload;
    return mdiSpeedometer;
  }
  if (unit === 'ms') return mdiTimerOutline;
  if (unit === 'w' || unit === 'kw') return mdiFlash;
  // A plain sensor is a thermometer only when it measures a temperature; any other unit gets a gauge.
  if (cap.display_type === 'sensor') return ['°c', '°f', 'k'].includes(unit) ? mdiThermometer : mdiGauge;
  return iconPath(null, cap.display_type);
}
