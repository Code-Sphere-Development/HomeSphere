<script lang="ts">
  import { infoValueIcon } from '../info-icon';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';
  import { describe, tileName } from './describe';

  /** `info_value`: the state of one capability with its name ("Alarmanlage · Scharf"); a click opens its details. */
  let { bound, config, host }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const text = $derived.by(() => {
    if (!b || !s) return '–';
    return s.availability === 'unavailable' ? host.t('tile.unavailable') : describe(b.cap, s, host.t, b.device.is_group).text;
  });
</script>

{#if b}
  <ChipBody labelPosition={labelPosition(config)} icon={infoValueIcon(b.cap, s, config.icon)} pairs={[{ value: text, label: tileName(b, config) }]} onclick={() => host.openDetails(b.cap.id)} />
{/if}
