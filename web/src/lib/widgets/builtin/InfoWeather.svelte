<script lang="ts">
  import { onMount } from 'svelte';
  import { currentState } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { pickWeather, weatherView } from '../home-data';
  import { weatherIcon } from '../weather-icons';
  import { mdiWeatherCloudyAlert } from '@mdi/js';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';

  /**
   * `info_weather`: the current weather as a chip ("7,4 °C Leicht bewölkt")
   * of the weather capability `capability_id` (none: the first one).
   */
  let { config, host }: WidgetProps = $props();

  const source = $derived(pickWeather($deviceSource.devices, config.capability_id));
  const view = $derived(source ? weatherView(source.cap, currentState(source.cap, $states.get(source.cap.id)), host.locale, host.t) : null);

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(source ? [source.cap.id] : []));
  onMount(() => () => watcher.stop());
</script>

<ChipBody
  labelPosition={labelPosition(config)}
  icon={view ? weatherIcon(view.condition, view.isDay) : mdiWeatherCloudyAlert}
  pairs={[{ value: view?.temperature == null ? '–' : `${formatNumber(view.temperature, { maximumFractionDigits: 1 })} °C`, label: view?.conditionLabel ?? host.t('widgets.weather.title') }]}
/>
