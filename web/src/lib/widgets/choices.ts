import type { Choice, Choices } from '$lib/admin/schema';
import type { Device } from '$lib/devices';
import { compareNames } from '$lib/floors';
import { t } from '$lib/i18n';
import { areaName, isMeasure, isTemperature, isWeatherCap, rowName, visibleCaps } from './home-data';
import { displayName } from '$lib/text';
import { lengthUnit } from '$lib/desk';

/** The formats of widget config schemas that are choices among the viewer's devices. */
export const DEVICE_FORMATS = ['capability', 'area', 'weather-capability', 'temperature-capability', 'measure-capability', 'humidity-capability', 'presence-capability', 'battery-capability', 'opening-capability', 'presence-entry', 'length-sensor-capability', 'length-number-capability'] as const;

/**
 * The choice sets for the formats of DEVICE_FORMATS, from the viewer's own
 * devices: "area" the rooms (by name), "weather-capability" the capabilities
 * of the weather contract (attributes.weather_contract == 1) and
 * "temperature-capability" the temperature sensors, both by name.
 */
export function deviceChoices(devices: Device[]): Choices {
  const areas = new Map<string, string>();
  const weather: Choice[] = [];
  const temps: Choice[] = [];
  const batteries: Choice[] = [];
  const hums: Choice[] = [];
  const measures: Choice[] = [];
  const presences: Choice[] = [];
  const openings: Choice[] = [];
  const presenceEntries: Choice[] = [];
  const lengthSensors: Choice[] = [];
  const lengthNumbers: Choice[] = [];
  const all: Choice[] = [];
  for (const { device, cap } of visibleCaps(devices)) {
    if (device.area) areas.set(device.area.id, device.area.name);
    all.push({ value: cap.id, label: [areaName(device), rowName(device, cap)].filter(Boolean).join(': ') });
    if (isWeatherCap(cap)) {
      const loc = typeof cap.attributes.location_name === 'string' ? cap.attributes.location_name : '';
      weather.push({ value: cap.id, label: loc && loc !== displayName(device.name) ? `${displayName(device.name)} (${loc})` : displayName(device.name) });
    }
    if (cap.display_type === 'battery') batteries.push({ value: cap.id, label: rowName(device, cap) });
    if (cap.type === 'sensor' && cap.display_type === 'humidity') hums.push({ value: cap.id, label: [areaName(device), rowName(device, cap)].filter(Boolean).join(': ') });
    if (cap.type === 'binary_sensor' && (cap.display_type === 'presence' || cap.display_type === 'motion'))
      presences.push({ value: cap.id, label: [areaName(device), rowName(device, cap)].filter(Boolean).join(': ') });
    if (cap.type === 'binary_sensor' && (cap.display_type === 'door' || cap.display_type === 'window'))
      openings.push({ value: cap.id, label: [areaName(device), rowName(device, cap)].filter(Boolean).join(': ') });
    if (cap.display_type === 'presence' && cap.key !== 'anyone') presenceEntries.push({ value: cap.id, label: cap.key.startsWith('person:') ? cap.name || displayName(device.name) : displayName(device.name) });
    if (lengthUnit(cap)) {
      const label = [areaName(device), rowName(device, cap)].filter(Boolean).join(': ');
      if (cap.type === 'sensor') lengthSensors.push({ value: cap.id, label });
      else if (cap.type === 'number') lengthNumbers.push({ value: cap.id, label });
    }
    if (isMeasure(cap) || isTemperature(cap)) {
      const kind = cap.display_type === 'temperature' ? '' : ` · ${t(`widgets.sensor_kinds.${cap.display_type}`)}`;
      measures.push({ value: cap.id, label: [areaName(device), rowName(device, cap)].filter(Boolean).join(': ') + kind });
    }
    if (isTemperature(cap)) temps.push({ value: cap.id, label: [areaName(device), rowName(device, cap)].filter(Boolean).join(': ') });
  }
  const byLabel = (a: Choice, b: Choice) => compareNames(a.label, b.label) || a.value.localeCompare(b.value);
  return {
    capability: all.sort(byLabel),
    area: [...areas].map(([value, label]) => ({ value, label })).sort(byLabel),
    'weather-capability': weather.sort(byLabel),
    'temperature-capability': temps.sort(byLabel),
    'measure-capability': measures.sort(byLabel),
    'humidity-capability': hums.sort(byLabel),
    'presence-capability': presences.sort(byLabel),
    'battery-capability': batteries.sort(byLabel),
    'opening-capability': openings.sort(byLabel),
    'presence-entry': presenceEntries.sort(byLabel),
    // Desk values: "none" leaves one out (an empty choice is the automatic one, see x-empty-label).
    'length-sensor-capability': [{ value: 'none', label: t('editor.config.desk_none') }, ...lengthSensors.sort(byLabel)],
    'length-number-capability': [{ value: 'none', label: t('editor.config.desk_none') }, ...lengthNumbers.sort(byLabel)]
  };
}
