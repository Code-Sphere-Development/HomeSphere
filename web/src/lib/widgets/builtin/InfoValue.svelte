<script lang="ts">
  import { infoValueIcon } from '../info-icon';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';
  import { useChipSiblings } from '../chip-siblings';
  import { describe, tileName } from './describe';
  import { stripRoom } from '../room-name';
  import { displayName } from '$lib/text';

  /**
   * `info_value`: the state of one capability with its name ("Alarmanlage · Scharf"); a click opens its details.
   * Several chips of one device in the same subheader (temperature and humidity of a sensor) would all carry the device name:
   * without an own name they then read "Wohnzimmer · Luftfeuchte" (the room, else the device name, then what the value is).
   */
  let { bound, config, host }: WidgetProps = $props();
  const siblings = useChipSiblings();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const text = $derived.by(() => {
    if (!b || !s) return '–';
    return s.availability === 'unavailable' ? host.t('tile.unavailable') : describe(b.cap, s, host.t, b.device.is_group).text;
  });
  const label = $derived.by(() => {
    if (!b) return '';
    const own = typeof config.name === 'string' && config.name.trim() !== '';
    if (own || siblings(b.device.id) < 2) return tileName(b, config);
    const device = displayName(b.device.name);
    const area = b.device.area?.name ?? '';
    // "Klimasensor Wohnzimmer" in the room Wohnzimmer: the room alone tells the devices of a home apart
    const short = area && stripRoom(device, area) !== device ? area : device;
    const key = `display_types.${b.cap.display_type}`;
    const kind = host.t(key);
    const what = b.cap.name?.trim() || (kind !== key ? kind : '');
    return what ? `${short} · ${what}` : tileName(b, config);
  });
</script>

{#if b}
  <ChipBody labelPosition={labelPosition(config)} icon={infoValueIcon(b.cap, s, config.icon)} pairs={[{ value: text, label }]} onclick={() => host.openDetails(b.cap.id)} />
{/if}
