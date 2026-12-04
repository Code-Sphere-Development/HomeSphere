<script lang="ts">
  import { bool, num } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import type { WidgetProps } from '../contract';
  import AreaDetails from './AreaDetails.svelte';

  /**
   * `area`: counts over the capabilities of one area that the viewer may see
   * (lights on, open doors/windows, mean temperature and humidity). Tap lists
   * those capabilities; each opens its details.
   */
  let { bound, host }: WidgetProps = $props();

  let open = $state(false);

  const areaName = $derived(bound[0]?.device.area?.name ?? host.t('widgets.area.unnamed'));
  const stateOf = (id: string) => host.state(id);
  const counts = $derived.by(() => {
    let lights = 0;
    let opened = 0;
    const temps: number[] = [];
    const hums: number[] = [];
    for (const { cap } of bound) {
      const s = stateOf(cap.id);
      if (!s || s.availability === 'unavailable') continue;
      switch (cap.display_type) {
        case 'light':
          if (bool(s.reported, 'on') === true) lights++;
          break;
        case 'door':
        case 'window':
          if (bool(s.reported, 'on') === true) opened++;
          break;
        case 'temperature': {
          const v = num(s.reported, 'value');
          if (v !== undefined) temps.push(v);
          break;
        }
        case 'humidity': {
          const v = num(s.reported, 'value');
          if (v !== undefined) hums.push(v);
          break;
        }
      }
    }
    const mean = (a: number[]) => (a.length ? a.reduce((x, y) => x + y, 0) / a.length : undefined);
    return { lights, opened, temp: mean(temps), hum: mean(hums) };
  });
  const lines = $derived.by(() => {
    const out: string[] = [];
    if (bound.some((b) => b.cap.display_type === 'light')) out.push(host.t('widgets.area.lights_on', { count: counts.lights }));
    if (bound.some((b) => b.cap.display_type === 'door' || b.cap.display_type === 'window'))
      out.push(host.t('widgets.area.open', { count: counts.opened }));
    if (counts.temp !== undefined)
      out.push(host.t('widgets.area.temperature', { value: `${formatNumber(counts.temp, { maximumFractionDigits: 1 })} °C` }));
    if (counts.hum !== undefined)
      out.push(host.t('widgets.area.humidity', { value: `${formatNumber(counts.hum, { maximumFractionDigits: 0 })} %` }));
    return out;
  });
</script>

{#if bound.length > 0}
  <button type="button" class="area" aria-label={host.t('widgets.area.details', { name: areaName })} onclick={() => (open = true)}>
    <strong>{areaName}</strong>
    {#each lines as l (l)}<span>{l}</span>{/each}
    {#if lines.length === 0}<span class="meta">{host.t('widgets.area.nothing')}</span>{/if}
  </button>
{/if}

{#if open}
  <AreaDetails {bound} {host} name={areaName} onclose={() => (open = false)} />
{/if}

<style>
  .area {
    all: unset;
    box-sizing: border-box;
    width: 100%;
    height: 100%;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    cursor: pointer;
    color: var(--color-text);
  }
  .area:focus-visible {
    outline: 2px solid var(--color-focus, currentColor);
    outline-offset: -2px;
  }
  .area strong,
  .area span {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  @container tile (max-height: 6.5rem) {
    .area {
      padding: var(--space-2) var(--space-3);
      justify-content: center;
      gap: 0;
    }
    .area span:nth-of-type(n + 2) {
      display: none;
    }
  }
  @container tile (max-height: 11rem) {
    .area span:nth-of-type(n + 4) {
      display: none;
    }
  }
</style>
