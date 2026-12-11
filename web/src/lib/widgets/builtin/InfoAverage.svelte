<script lang="ts">
  import { formatNumber } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import { average, infoDisplayType, measurement } from '../aggregate';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';
  import { unitOf } from './describe';

  /**
   * `info_average`: the mean of a measuring display type ("Ø Temperatur
   * 21,5 °C") over the viewer's own sensors of that type (`bound`, no
   * groups); unavailable sensors are left out. Without a value: "–".
   */
  let { config, bound, host }: WidgetProps = $props();

  const dt = $derived(infoDisplayType({ config }));
  const measured = $derived(
    bound.flatMap((b) => {
      const s = host.state(b.cap.id);
      const v = s ? measurement(s) : undefined;
      return v === undefined ? [] : [{ v, unit: unitOf(b.cap, s!) }];
    })
  );
  const value = $derived.by(() => {
    const avg = average(measured.map((m) => m.v));
    if (avg === null) return '–';
    const unit = measured.find((m) => m.unit)?.unit ?? '';
    const n = formatNumber(avg, { maximumFractionDigits: 1 });
    return unit ? `${n} ${unit}` : n;
  });
</script>

<ChipBody labelPosition={labelPosition(config)} icon={iconPath(null, dt)} pairs={[{ value, label: host.t(`widgets.info.average.${dt}`) }]} />
