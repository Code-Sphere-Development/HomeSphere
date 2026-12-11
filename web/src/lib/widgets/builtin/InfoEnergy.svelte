<script lang="ts">
  import { mdiLightningBolt } from '@mdi/js';
  import { formatEnergy } from '$lib/energy';
  import type { WidgetProps } from '../contract';
  import { energyToday } from '../energy-source';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';

  /**
   * `info_energy`: today's consumption ("3,4 kWh heute") from the long-term
   * statistics of the viewer's energy counters; the hour in progress is not
   * compiled yet, so the value trails by up to an hour. "–" until it loads.
   */
  let { config, host }: WidgetProps = $props();

  const value = $derived($energyToday.status === 'ready' ? formatEnergy($energyToday.data.kwh) : '–');
</script>

<ChipBody labelPosition={labelPosition(config)} icon={mdiLightningBolt} pairs={[{ value, label: host.t('widgets.energy.today') }]} />
