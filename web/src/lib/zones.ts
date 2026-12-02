import { mdiCartOutline, mdiHomeOutline, mdiMapMarkerOutline, mdiOfficeBuildingOutline, mdiParking, mdiSchoolOutline, mdiTreeOutline } from '@mdi/js';

/** The icons a zone (Bereich) can have: the stored id, its SVG path and the i18n key of its name. */
export const ZONE_ICONS = [
  { id: 'mdi:home-outline', path: mdiHomeOutline, label: 'admin.zones.icons.home' },
  { id: 'mdi:parking', path: mdiParking, label: 'admin.zones.icons.parking' },
  { id: 'mdi:office-building-outline', path: mdiOfficeBuildingOutline, label: 'admin.zones.icons.office' },
  { id: 'mdi:tree-outline', path: mdiTreeOutline, label: 'admin.zones.icons.garden' },
  { id: 'mdi:school-outline', path: mdiSchoolOutline, label: 'admin.zones.icons.school' },
  { id: 'mdi:cart-outline', path: mdiCartOutline, label: 'admin.zones.icons.shop' },
  { id: 'mdi:map-marker-outline', path: mdiMapMarkerOutline, label: 'admin.zones.icons.pin' }
];

/** The SVG path of a stored zone icon id; the plain pin for none or an unknown one. */
export const zoneIconPath = (id: string | null | undefined) => ZONE_ICONS.find((i) => i.id === id)?.path ?? mdiMapMarkerOutline;

/** Radius presets in metres; any other value between the bounds is allowed, too. */
export const RADIUS_PRESETS = [50, 100, 250, 500, 1000];
export const MIN_RADIUS = 10;
export const MAX_RADIUS = 50000;
export const DEFAULT_RADIUS = 100;

/** A link to the place on OpenStreetMap (https; the coordinates are numbers, so nothing else can get into the URL). */
export function osmUrl(lat: number, lon: number): string {
  return `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=17/${lat}/${lon}`;
}

/** Whether a radius is a whole number of metres within the bounds. */
export const validRadius = (r: number) => Number.isInteger(r) && r >= MIN_RADIUS && r <= MAX_RADIUS;
