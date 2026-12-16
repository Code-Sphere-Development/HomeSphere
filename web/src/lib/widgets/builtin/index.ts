import type { Component } from 'svelte';
import specs from '../builtin-specs.json';
import type { Locale, WidgetProps } from '../contract';
import { registry, specFromJSON, type BuiltinSpecJSON, type Registry } from '../registry';
import Area from './Area.svelte';
import CalendarAgenda from './CalendarAgenda.svelte';
import CalendarMonth from './CalendarMonth.svelte';
import Camera from './Camera.svelte';
import ChoreWeek from './ChoreWeek.svelte';
import Climate from './Climate.svelte';
import Clock from './Clock.svelte';
import Cover from './Cover.svelte';
import DeviceValues from './DeviceValues.svelte';
import Desk from './Desk.svelte';
import EnergyByDevice from './EnergyByDevice.svelte';
import EnergyFlow from './EnergyFlow.svelte';
import EnergyStats from './EnergyStats.svelte';
import EnergyUsage from './EnergyUsage.svelte';
import Graph from './Graph.svelte';
import Group from './Group.svelte';
import HealthList from './HealthList.svelte';
import Statistics from './Statistics.svelte';
import BatteryList from './BatteryList.svelte';
import HealthSummary from './HealthSummary.svelte';
import InfoAverage from './InfoAverage.svelte';
import InfoCalendar from './InfoCalendar.svelte';
import InfoCalendarSelect from './InfoCalendarSelect.svelte';
import InfoCount from './InfoCount.svelte';
import LightsOff from './LightsOff.svelte';
import InfoEnergy from './InfoEnergy.svelte';
import InfoHealth from './InfoHealth.svelte';
import InfoPower from './InfoPower.svelte';
import InfoTasks from './InfoTasks.svelte';
import InfoValue from './InfoValue.svelte';
import Light from './Light.svelte';
import Lock from './Lock.svelte';
import Media from './Media.svelte';
import MediaRemote from './MediaRemote.svelte';
import Printer from './Printer.svelte';
import PowerList from './PowerList.svelte';
import MapWidget from './Map.svelte';
import Spacer from './Spacer.svelte';
import TaskList from './TaskList.svelte';
import Text from './Text.svelte';
import Tile from './Tile.svelte';
import Value from './Value.svelte';
import InfoWeather from './InfoWeather.svelte';
import OpeningList from './OpeningList.svelte';
import Presence from './Presence.svelte';
import InfoTimer from './InfoTimer.svelte';
import NewsList from './NewsList.svelte';
import NumberSlider from './NumberSlider.svelte';
import Room from './Room.svelte';
import Timer from './Timer.svelte';
import TemperatureList from './TemperatureList.svelte';
import Vacuum from './Vacuum.svelte';
import Weather from './Weather.svelte';

type Meta = { title: Record<Locale, string>; icon: string; component: Component<WidgetProps> };

/**
 * Title, icon and component of each built-in with a component. Sizes and
 * bindings come only from builtin-specs.json (shared with the core); types
 * listed there without an entry here are not registered.
 */
const builtins: Record<string, Meta> = {
  tile: { title: { de: 'Kachel', en: 'Tile' }, icon: 'mdi:toggle-switch', component: Tile },
  light: { title: { de: 'Licht', en: 'Light' }, icon: 'mdi:lightbulb', component: Light },
  climate: { title: { de: 'Klima', en: 'Climate' }, icon: 'mdi:thermostat', component: Climate },
  cover: { title: { de: 'Rollladen', en: 'Cover' }, icon: 'mdi:window-shutter', component: Cover },
  desk: { title: { de: 'Schreibtisch', en: 'Desk' }, icon: 'mdi:desk', component: Desk },
  lock: { title: { de: 'Schloss', en: 'Lock' }, icon: 'mdi:lock', component: Lock },
  media: { title: { de: 'Medien', en: 'Media' }, icon: 'mdi:television-play', component: Media },
  media_remote: { title: { de: 'Fernbedienung', en: 'Remote control' }, icon: 'mdi:remote', component: MediaRemote },
  vacuum: { title: { de: 'Staubsauger', en: 'Vacuum' }, icon: 'mdi:robot-vacuum', component: Vacuum },
  printer: { title: { de: '3D-Drucker', en: '3D printer' }, icon: 'mdi:printer-3d', component: Printer },
  value: { title: { de: 'Messwert', en: 'Value' }, icon: 'mdi:numeric', component: Value },
  device_values: { title: { de: 'Gerätewerte', en: 'Device values' }, icon: 'mdi:thermometer-lines', component: DeviceValues },
  graph: { title: { de: 'Verlauf', en: 'Graph' }, icon: 'mdi:chart-line', component: Graph },
  area: { title: { de: 'Raum', en: 'Area' }, icon: 'mdi:door', component: Area },
  room: { title: { de: 'Raumkarte', en: 'Room card' }, icon: 'mdi:sofa', component: Room },
  number: { title: { de: 'Zahl (Regler)', en: 'Number (slider)' }, icon: 'mdi:numeric', component: NumberSlider },
  timer: { title: { de: 'Timer', en: 'Timer' }, icon: 'mdi:timer-outline', component: Timer },
  news_list: { title: { de: 'Nachrichten', en: 'News' }, icon: 'mdi:newspaper-variant-outline', component: NewsList },
  camera: { title: { de: 'Kamera', en: 'Camera' }, icon: 'mdi:cctv', component: Camera },
  group: { title: { de: 'Gruppe', en: 'Group' }, icon: 'mdi:lightbulb-group', component: Group },
  health_summary: {
    title: { de: 'Gesundheit (Übersicht)', en: 'Health (summary)' },
    icon: 'mdi:heart-pulse',
    component: HealthSummary
  },
  statistics: { title: { de: 'Statistik', en: 'Statistics' }, icon: 'mdi:chart-line', component: Statistics },
  health_list: { title: { de: 'Gesundheit (Liste)', en: 'Health (list)' }, icon: 'mdi:heart-pulse', component: HealthList },
  battery_list: { title: { de: 'Batteriestände', en: 'Battery levels' }, icon: 'mdi:battery', component: BatteryList },
  weather: { title: { de: 'Wetter', en: 'Weather' }, icon: 'mdi:weather-partly-cloudy', component: Weather },
  presence: { title: { de: 'Anwesenheit', en: 'Presence' }, icon: 'mdi:account-multiple', component: Presence },
  temperature_list: { title: { de: 'Temperaturen', en: 'Temperatures' }, icon: 'mdi:thermometer', component: TemperatureList },
  opening_list: { title: { de: 'Fenster & Türen', en: 'Windows & doors' }, icon: 'mdi:window-open-variant', component: OpeningList },
  task_list: { title: { de: 'Aufgabenliste', en: 'Task list' }, icon: 'mdi:format-list-checks', component: TaskList },
  chore_week: { title: { de: 'Putzplan', en: 'Chore plan' }, icon: 'mdi:calendar', component: ChoreWeek },
  calendar_agenda: { title: { de: 'Termine', en: 'Agenda' }, icon: 'mdi:calendar-text', component: CalendarAgenda },
  calendar_month: { title: { de: 'Monat', en: 'Month' }, icon: 'mdi:calendar-month', component: CalendarMonth },
  energy_usage: { title: { de: 'Verbrauch', en: 'Consumption' }, icon: 'mdi:chart-bar', component: EnergyUsage },
  power_list: { title: { de: 'Gerade an', en: 'On right now' }, icon: 'mdi:flash', component: PowerList },
  energy_by_device: { title: { de: 'Wer verbraucht am meisten?', en: 'Who uses the most?' }, icon: 'mdi:lightning-bolt', component: EnergyByDevice },
  energy_stats: { title: { de: 'Energie-Kennzahlen', en: 'Energy figures' }, icon: 'mdi:gauge', component: EnergyStats },
  energy_flow: { title: { de: 'Energieverteilung', en: 'Energy distribution' }, icon: 'mdi:lightning-bolt', component: EnergyFlow },
  clock: { title: { de: 'Uhr', en: 'Clock' }, icon: 'mdi:clock-outline', component: Clock },
  text: { title: { de: 'Text', en: 'Text' }, icon: 'mdi:format-text', component: Text },
  spacer: { title: { de: 'Abstand', en: 'Spacer' }, icon: 'mdi:arrow-expand-horizontal', component: Spacer },
  // Info chips (zone "subheader" in builtin-specs.json): only in a tab's subheader, never offered for the grid.
  info_value: { title: { de: 'Info: Wert', en: 'Info: value' }, icon: 'mdi:numeric', component: InfoValue },
  lights_off: { title: { de: 'Info: Alle Lichter aus', en: 'Info: all lights off' }, icon: 'mdi:lightbulb-off', component: LightsOff },
  info_count: { title: { de: 'Info: Anzahl', en: 'Info: count' }, icon: 'mdi:numeric', component: InfoCount },
  info_average: { title: { de: 'Info: Mittelwert', en: 'Info: average' }, icon: 'mdi:thermometer', component: InfoAverage },
  info_tasks: { title: { de: 'Info: Aufgaben', en: 'Info: tasks' }, icon: 'mdi:format-list-checks', component: InfoTasks },
  info_health: { title: { de: 'Info: Probleme', en: 'Info: problems' }, icon: 'mdi:heart-pulse', component: InfoHealth },
  info_calendar: { title: { de: 'Info: Nächster Termin', en: 'Info: next event' }, icon: 'mdi:calendar', component: InfoCalendar },
  info_calendar_select: {
    title: { de: 'Info: Kalenderauswahl', en: 'Info: calendar selection' },
    icon: 'mdi:calendar-check',
    component: InfoCalendarSelect
  },
  info_weather: { title: { de: 'Info: Wetter', en: 'Info: weather' }, icon: 'mdi:weather-partly-cloudy', component: InfoWeather },
  info_timer: { title: { de: 'Info: Timer', en: 'Info: timer' }, icon: 'mdi:timer-outline', component: InfoTimer },
  info_power: { title: { de: 'Info: Leistung', en: 'Info: power' }, icon: 'mdi:flash', component: InfoPower },
  info_energy: { title: { de: 'Info: Verbrauch heute', en: 'Info: consumption today' }, icon: 'mdi:lightning-bolt', component: InfoEnergy },
  map: { title: { de: 'Karte', en: 'Map' }, icon: 'mdi:map', component: MapWidget }
};

/** Registers every built-in that has a component (idempotent). */
export function registerBuiltins(r: Registry = registry): void {
  for (const j of specs as BuiltinSpecJSON[]) {
    const m = builtins[j.type];
    if (m) r.registerBuiltin(specFromJSON(j, m.title, m.icon), m.component);
  }
}

registerBuiltins();
