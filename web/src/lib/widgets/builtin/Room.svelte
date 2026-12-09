<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { currentState, type Capability } from '$lib/devices';
  import { appIcons, namedIcon } from '$lib/icons';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { shows } from '../display';
  import { formatHumidity, formatTemperature, roomIcon, roomView } from '../ha-widgets';
  import { visibleCaps } from '../home-data';
  import AreaDetails from './AreaDetails.svelte';

  /**
   * `room`: a room card (like a Mushroom template card) for one area:
   * name, occupancy text (Belegt / Frei / Offline, "Im Bett" with a sleep
   * badge when the optional bed sensor is on), temperature and humidity.
   * The icon is filled and green while the room is occupied, outline and
   * muted otherwise. By default everything comes from the capabilities of
   * the room; `occupancy_capability_id`, `bed_capability_id`,
   * `temperature_capability_id` and `humidity_capability_id` pick a
   * capability from any room instead. Tap opens the room's details.
   * Display: `icon`, `name`, `show_state`, `show_temperature`, `show_humidity`.
   */
  let { bound, config, host }: WidgetProps = $props();

  let open = $state(false);

  const boundIds = $derived(new Set(bound.map((b) => b.cap.id)));
  // Override capabilities may live in another room: found among the viewer's devices.
  const others = $derived(new Map(visibleCaps($deviceSource.devices).map(({ cap }) => [cap.id, cap])));
  const stateOf = (cap: Capability) => (boundIds.has(cap.id) ? host.state(cap.id) : currentState(cap, $states.get(cap.id)));
  const lookup = (id: string) => {
    const cap = bound.find((b) => b.cap.id === id)?.cap ?? others.get(id);
    return cap ? { cap, state: stateOf(cap) } : undefined;
  };
  const view = $derived(roomView(bound, config, lookup, stateOf));

  const overrideIds = $derived(
    ['occupancy_capability_id', 'bed_capability_id', 'temperature_capability_id', 'humidity_capability_id']
      .map((k) => (typeof config[k] === 'string' ? (config[k] as string) : ''))
      .filter((id) => id !== '' && !boundIds.has(id))
  );
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(overrideIds));
  onMount(() => () => watcher.stop());

  const areaName = $derived(bound[0]?.device.area?.name ?? host.t('widgets.area.unnamed'));
  const name = $derived(typeof config.name === 'string' && config.name.trim() ? config.name.trim() : areaName);
  const occupied = $derived(view.occupancy === 'occupied' || view.occupancy === 'bed');
  const icon = $derived(roomIcon(config.icon, occupied));
  const status = $derived(host.t(`widgets.room.${view.occupancy}`));
  const readings = $derived(
    [
      shows(config, 'show_temperature') && view.temperature !== undefined ? formatTemperature(view.temperature) : '',
      shows(config, 'show_humidity') && view.humidity !== undefined ? formatHumidity(view.humidity) : ''
    ].filter(Boolean)
  );
</script>

{#if bound.length > 0}
  <button
    type="button"
    class="room"
    class:occupied
    class:offline={view.occupancy === 'offline'}
    data-occupancy={view.occupancy}
    aria-haspopup="dialog"
    aria-label={host.t('widgets.area.details', { name })}
    onclick={() => (open = true)}
  >
    <span class="sym">
      <Icon path={icon} size="1.4rem" />
      {#if view.occupancy === 'bed'}<span class="badge" data-testid="room-bed-badge"><Icon path={namedIcon('mdi:sleep')!} size="0.8rem" /></span>{/if}
    </span>
    <span class="text">
      <span class="name">{name}</span>
      {#if shows(config, 'show_state')}
        <span class="status" data-testid="room-status">
          {#if view.occupancy === 'offline'}<Icon path={appIcons.unavailable} size="1em" />{/if}{status}
        </span>
      {/if}
    </span>
    {#if readings.length > 0}
      <span class="readings" data-testid="room-readings">
        {#each readings as r (r)}<span>{r}</span>{/each}
      </span>
    {/if}
  </button>
{/if}

{#if open}
  <AreaDetails {bound} {host} name={areaName} onclose={() => (open = false)} />
{/if}

<style>
  .room {
    all: unset;
    box-sizing: border-box;
    width: 100%;
    height: 100%;
    min-height: 2.75rem;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: var(--space-3);
    cursor: pointer;
    color: var(--color-text);
    background: var(--dash-card-inner, var(--color-surface-raised));
    border-radius: inherit;
    -webkit-tap-highlight-color: transparent;
  }
  .room:hover {
    background: color-mix(in srgb, var(--color-surface-raised) 94%, var(--color-text));
  }
  .room:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: -3px;
  }
  .sym {
    position: relative;
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 2.5rem;
    height: 2.5rem;
    border-radius: 50%;
    background: color-mix(in srgb, var(--color-text) 7%, transparent);
    color: var(--color-text-muted);
  }
  .occupied .sym {
    background: color-mix(in srgb, var(--color-ok) 22%, transparent);
    color: var(--color-ok);
  }
  .badge {
    position: absolute;
    right: -0.15rem;
    bottom: -0.15rem;
    display: inline-grid;
    place-items: center;
    width: 1.1rem;
    height: 1.1rem;
    border-radius: 50%;
    background: var(--color-ok);
    color: var(--color-surface-raised);
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  .name {
    font-size: 0.875rem;
    font-weight: 600;
    line-height: 1.25;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .status {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    font-size: var(--font-size-m);
    color: var(--color-text-muted);
    flex: none;
    white-space: nowrap;
  }
  .occupied .status {
    color: var(--color-ok);
    font-weight: 600;
  }
  .offline {
    outline: 1px dashed var(--color-warn);
    outline-offset: -1px;
  }
  .offline .status {
    color: var(--color-warn);
  }
  .readings {
    flex: none;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    font-size: var(--font-size-m);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    line-height: 1.25;
    white-space: nowrap;
  }
  .readings span:nth-child(2) {
    color: var(--color-text-muted);
    font-weight: 500;
  }
  /* Narrow: the readings go below the name. */
  @container tile (max-width: 14rem) {
    .room {
      flex-wrap: wrap;
      align-content: center;
      gap: var(--space-1) var(--space-2);
    }
    .readings {
      flex: 1 0 100%;
      flex-direction: row;
      justify-content: flex-start;
      gap: var(--space-2);
      font-size: var(--font-size-s);
    }
  }
  /* Narrow and one row high: smaller symbol and padding so symbol, texts and readings fit; the status is never cut. */
  @container tile (max-width: 14rem) and (max-height: 8rem) {
    .room {
      padding: var(--space-2) var(--space-3);
      row-gap: 2px;
    }
    .sym {
      width: 2rem;
      height: 2rem;
    }
    .sym :global(svg) {
      width: 1.15rem;
      height: 1.15rem;
    }
    .readings {
      padding-left: calc(2rem + var(--space-2));
    }
  }
  /* One cell: no round symbol; name, state and readings stack. */
  @container tile (max-width: 8rem) and (max-height: 8rem) {
    .room {
      padding: var(--space-2) var(--space-3);
      gap: 0;
    }
    .sym {
      display: none;
    }
    .text {
      flex: 1 0 100%;
    }
    .readings {
      padding-left: 0;
      flex-wrap: wrap;
      gap: 0 var(--space-2);
    }
    .occupied {
      box-shadow: inset 3px 0 0 var(--color-ok);
    }
  }
  /* Tall: symbol on top, readings large at the bottom. */
  @container tile (min-height: 8rem) and (min-width: 8.1rem) {
    .room {
      flex-direction: column;
      align-items: stretch;
      justify-content: space-between;
      flex-wrap: nowrap;
      padding: var(--space-4);
    }
    .text {
      flex: none;
    }
    .readings {
      flex: none;
      flex-direction: row;
      justify-content: flex-start;
      gap: var(--space-3);
      font-size: var(--font-size-l);
    }
  }
</style>
