// Pairing hints per vendor. The texts live in i18n/{de,en}.json under
// hintKey; this table only says which vendors exist and in which order the
// selection lists them ("other" stays last).
export const PAIRING_VENDORS = [
  { id: 'aqara', labelKey: 'zigbee.pair.vendor.aqara', hintKey: 'zigbee.pair.hint.aqara' },
  { id: 'ikea', labelKey: 'zigbee.pair.vendor.ikea', hintKey: 'zigbee.pair.hint.ikea' },
  { id: 'hue', labelKey: 'zigbee.pair.vendor.hue', hintKey: 'zigbee.pair.hint.hue' },
  { id: 'sonoff', labelKey: 'zigbee.pair.vendor.sonoff', hintKey: 'zigbee.pair.hint.sonoff' },
  { id: 'tuya', labelKey: 'zigbee.pair.vendor.tuya', hintKey: 'zigbee.pair.hint.tuya' },
  { id: 'other', labelKey: 'zigbee.pair.vendor.other', hintKey: 'zigbee.pair.hint.other' }
];

export function vendorById(id) {
  return PAIRING_VENDORS.find((v) => v.id === id) || PAIRING_VENDORS[PAIRING_VENDORS.length - 1];
}
