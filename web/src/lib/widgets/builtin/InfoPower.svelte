<script lang="ts">
  import { mdiFlash } from '@mdi/js';
  import { formatPower, watts } from '$lib/energy';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';

  /**
   * `info_power`: the power drawn right now ("1,2 kW Leistung"), the sum of
   * the viewer's own power sensors (`bound`, no groups); unavailable ones are
   * left out. Without a value: "–". Meters and sub-meters are not told apart,
   * so a whole-home meter beside sub-meters counts twice.
   */
  let { config, bound, host }: WidgetProps = $props();

  const total = $derived.by(() => {
    let sum: number | null = null;
    for (const b of bound) {
      const s = host.state(b.cap.id);
      const w = s ? watts(b.cap, s) : null;
      if (w !== null) sum = (sum ?? 0) + w;
    }
    return sum;
  });
</script>

<ChipBody labelPosition={labelPosition(config)} icon={mdiFlash} pairs={[{ value: total === null ? '–' : formatPower(total), label: host.t('widgets.energy.power') }]} />
