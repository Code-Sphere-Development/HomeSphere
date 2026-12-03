import {
  mdiCalendarClock,
  mdiAccount,
  mdiBullhorn,
  mdiTextBoxOutline,
  mdiAirFilter,
  mdiAlarmLight,
  mdiAlertCircleOutline,
  mdiApplicationOutline,
  mdiArrowExpandHorizontal,
  mdiBattery,
  mdiBed,
  mdiCalendar,
  mdiCar,
  mdiCctv,
  mdiChartBar,
  mdiChartLine,
  mdiCheckboxBlankCircleOutline,
  mdiCheckboxMarkedOutline,
  mdiChip,
  mdiClockOutline,
  mdiCog,
  mdiPencil,
  mdiDesk,
  mdiDevices,
  mdiDishwasher,
  mdiDoor,
  mdiDotsHorizontal,
  mdiFan,
  mdiFlask,
  mdiFlower,
  mdiFormatListBulleted,
  mdiFormatListChecks,
  mdiFormatText,
  mdiFridge,
  mdiGarage,
  mdiGarageOpen,
  mdiGestureTapButton,
  mdiGraph,
  mdiHeartPulse,
  mdiHelpCircleOutline,
  mdiHome,
  mdiFlash,
  mdiHomeAutomation,
  mdiHomeImportOutline,
  mdiLeaf,
  mdiLightbulb,
  mdiLightbulbGroup,
  mdiLightbulbOutline,
  mdiLightningBolt,
  mdiLock,
  mdiLockOpenVariant,
  mdiMenu,
  mdiClose,
  mdiMenuOpen,
  mdiMotionSensor,
  mdiLanConnect,
  mdiNumeric,
  mdiPencilOff,
  mdiPlusNetwork,
  mdiPower,
  mdiPowerSocketEu,
  mdiPuzzle,
  mdiRadiator,
  mdiRobotVacuum,
  mdiShape,
  mdiShieldAccount,
  mdiShieldHome,
  mdiShieldLock,
  mdiShieldOff,
  mdiSilverwareForkKnife,
  mdiSofa,
  mdiSpeaker,
  mdiSunThermometer,
  mdiSync,
  mdiTelevision,
  mdiTelevisionPlay,
  mdiPrinter3d,
  mdiRemote,
  mdiThermometer,
  mdiThermostat,
  mdiToggleSwitch,
  mdiViewDashboard,
  mdiWashingMachine,
  mdiWater,
  mdiSmokeDetector,
  mdiMoleculeCo,
  mdiWaterPercent,
  mdiWeatherNight,
  mdiWeatherSunny,
  mdiWindowClosedVariant,
  mdiWindowShutter,
  mdiZigbee
} from '@mdi/js';

/**
 * The Material Design Icons the app knows by name ("mdi:<name>"). Only
 * these are bundled (importing all of @mdi/js would add megabytes); an
 * unknown name falls back to the display type's icon.
 */
const named: Record<string, string> = {
  account: mdiAccount,
  'air-filter': mdiAirFilter,
  'alarm-light': mdiAlarmLight,
  'alert-circle-outline': mdiAlertCircleOutline,
  'arrow-expand-horizontal': mdiArrowExpandHorizontal,
  battery: mdiBattery,
  bed: mdiBed,
  calendar: mdiCalendar,
  car: mdiCar,
  cctv: mdiCctv,
  'chart-line': mdiChartLine,
  'checkbox-blank-circle-outline': mdiCheckboxBlankCircleOutline,
  'checkbox-marked-outline': mdiCheckboxMarkedOutline,
  chip: mdiChip,
  'clock-outline': mdiClockOutline,
  cog: mdiCog,
  desk: mdiDesk,
  devices: mdiDevices,
  dishwasher: mdiDishwasher,
  door: mdiDoor,
  'dots-horizontal': mdiDotsHorizontal,
  fan: mdiFan,
  flask: mdiFlask,
  flower: mdiFlower,
  'format-list-bulleted': mdiFormatListBulleted,
  'format-list-checks': mdiFormatListChecks,
  'format-text': mdiFormatText,
  fridge: mdiFridge,
  garage: mdiGarage,
  'garage-open': mdiGarageOpen,
  'gesture-tap-button': mdiGestureTapButton,
  graph: mdiGraph,
  'heart-pulse': mdiHeartPulse,
  'help-circle-outline': mdiHelpCircleOutline,
  home: mdiHome,
  'home-automation': mdiHomeAutomation,
  'home-import-outline': mdiHomeImportOutline,
  leaf: mdiLeaf,
  lightbulb: mdiLightbulb,
  'lightbulb-group': mdiLightbulbGroup,
  'lightbulb-outline': mdiLightbulbOutline,
  'lightning-bolt': mdiLightningBolt,
  flash: mdiFlash,
  'chart-bar': mdiChartBar,
  lock: mdiLock,
  'lock-open-variant': mdiLockOpenVariant,
  'motion-sensor': mdiMotionSensor,
  numeric: mdiNumeric,
  'pencil-off': mdiPencilOff,
  'plus-network': mdiPlusNetwork,
  power: mdiPower,
  'power-socket-eu': mdiPowerSocketEu,
  puzzle: mdiPuzzle,
  radiator: mdiRadiator,
  'robot-vacuum': mdiRobotVacuum,
  shape: mdiShape,
  'shield-account': mdiShieldAccount,
  'shield-home': mdiShieldHome,
  'shield-lock': mdiShieldLock,
  'shield-off': mdiShieldOff,
  'silverware-fork-knife': mdiSilverwareForkKnife,
  sofa: mdiSofa,
  speaker: mdiSpeaker,
  'sun-thermometer': mdiSunThermometer,
  sync: mdiSync,
  television: mdiTelevision,
  'television-play': mdiTelevisionPlay,
  'printer-3d': mdiPrinter3d,
  remote: mdiRemote,
  thermometer: mdiThermometer,
  thermostat: mdiThermostat,
  'toggle-switch': mdiToggleSwitch,
  'view-dashboard': mdiViewDashboard,
  'washing-machine': mdiWashingMachine,
  water: mdiWater,
  'water-percent': mdiWaterPercent,
  'weather-night': mdiWeatherNight,
  'weather-sunny': mdiWeatherSunny,
  'window-closed-variant': mdiWindowClosedVariant,
  'window-shutter': mdiWindowShutter,
  zigbee: mdiZigbee
};

/** The icon of each display type (internal/devices displayCompat). */
const byDisplayType: Record<string, string> = {
  light: mdiLightbulb,
  outlet: mdiPowerSocketEu,
  door: mdiDoor,
  window: mdiWindowClosedVariant,
  motion: mdiMotionSensor,
  connectivity: mdiLanConnect,
  presence: mdiAccount,
  announce: mdiBullhorn,
  text: mdiTextBoxOutline,
  water: mdiWater,
  smoke: mdiSmokeDetector,
  co: mdiMoleculeCo,
  temperature: mdiThermometer,
  humidity: mdiWaterPercent,
  battery: mdiBattery,
  air_quality: mdiAirFilter,
  timestamp: mdiCalendarClock,
  heating: mdiRadiator,
  switch: mdiToggleSwitch,
  lock: mdiLock,
  cover: mdiWindowShutter,
  climate: mdiThermostat,
  fan: mdiFan,
  vacuum: mdiRobotVacuum,
  alarm: mdiShieldHome,
  sensor: mdiThermometer,
  binary_sensor: mdiCheckboxBlankCircleOutline,
  number: mdiNumeric,
  select: mdiFormatListBulleted,
  camera: mdiCctv,
  media_player: mdiTelevision,
  button: mdiGestureTapButton,
  event: mdiGestureTapButton,
  generic: mdiShape
};

const fallback = mdiHelpCircleOutline;

/** The SVG path for a known icon name ("mdi:lightbulb"), else undefined. */
export function namedIcon(icon?: string | null): string | undefined {
  const name = icon?.startsWith('mdi:') ? icon.slice(4) : '';
  return name && Object.hasOwn(named, name) ? named[name] : undefined;
}

/** The names of the known icons (without "mdi:"), sorted: suggestions for icon fields. */
export const ICON_NAMES: readonly string[] = Object.keys(named).sort();

/**
 * Normalises what someone typed into an icon field: a known icon with or
 * without the "mdi:" prefix ("home", "MDI:Home") becomes "mdi:home"; empty
 * stays ""; an unknown name gives null (it would show the fallback icon).
 */
export function normalizeIcon(raw: string): string | null {
  const s = raw.trim().toLowerCase();
  if (s === '') return '';
  const name = s.startsWith('mdi:') ? s.slice(4) : s;
  return Object.hasOwn(named, name) ? `mdi:${name}` : null;
}

/**
 * The SVG path for an icon name ("mdi:lightbulb"); an empty or unknown name
 * falls back to the default icon of the display type, then to a neutral one.
 */
export function iconPath(icon?: string | null, displayType?: string | null): string {
  const known = namedIcon(icon);
  if (known) return known;
  if (displayType && Object.hasOwn(byDisplayType, displayType)) return byDisplayType[displayType];
  return fallback;
}

/** App icons used by the shell, independent of data. */
export const appIcons = {
  settings: mdiCog,
  edit: mdiPencil,
  chart: mdiChartLine,
  admin: mdiShieldAccount,
  more: mdiDotsHorizontal,
  expandNav: mdiMenu,
  collapseNav: mdiMenuOpen,
  closeNav: mdiClose,
  dashboard: mdiViewDashboard,
  plugin: mdiPuzzle,
  app: mdiApplicationOutline,
  unavailable: mdiAlertCircleOutline,
  unknown: mdiHelpCircleOutline,
  pending: mdiSync,
  readOnly: mdiPencilOff,
  locked: mdiLock,
  unlocked: mdiLockOpenVariant,
  disarmed: mdiShieldOff,
  armed: mdiShieldLock
} as const;
