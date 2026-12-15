<script lang="ts">
  import Icon from '$lib/components/Icon.svelte';
  import { appIcons, iconPath } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { configuredTypes, ofTypes } from '../display-types';
  import { labelPosition } from '../display';
  import { roomOf, stripRoom, useSectionRoom } from '../room-name';
  import { describe } from './describe';

  /**
   * `device_values`: one card per device with its measured values (by
   * default temperature, humidity and air quality; `display_types` names
   * others). Device name on top (bold, wraps), the "…" top right opens the
   * details, below one value per capability: round symbol, label (the
   * capability's name, small and muted), value (bold, larger); a tap on a
   * value opens the details of that capability. `label_position`: the label
   * above (default) or below the value. Up to two values stand side by side;
   * from three on they are spread over one row. Nothing is ever cut off
   * silently: one row high (h = 1) the values stay in one row and shrink,
   * labels get an ellipsis (full text in the title), values wrap; taller
   * cards wrap them into a grid (two equal columns on a narrow screen). Only capabilities the viewer may see are shown (`bound`
   * holds exactly those of the device); a device without any of the wanted
   * types shows nothing.
   */
  let { bound, config, host }: WidgetProps = $props();

  const types = $derived(configuredTypes(config));
  const device = $derived(bound[0]?.device);
  const section = useSectionRoom();
  const fullName = $derived(typeof config.name === 'string' && config.name.trim() ? config.name.trim() : (device?.name ?? ''));
  // Under a room's heading the room is left out of the device name shown (not of a name set by hand); the title and the accessible names keep it whole.
  const name = $derived(typeof config.name === 'string' && config.name.trim() ? fullName : device ? stripRoom(fullName, roomOf(section(), device)) : fullName);
  const below = $derived(labelPosition(config) === 'below');

  const values = $derived(
    ofTypes(bound, types)
      .filter((b) => b.cap.level !== 'none')
      .map((b) => {
        const s = host.state(b.cap.id);
        const unavailable = !s || s.availability === 'unavailable';
        const label = b.cap.name?.trim() || host.t(`display_types.${b.cap.display_type}`);
        return {
          id: b.cap.id,
          label,
          unavailable,
          text: s && !unavailable ? describe(b.cap, s, host.t).text : '–',
          icon: iconPath(null, b.cap.display_type)
        };
      })
  );
</script>

{#if values.length > 0}
  <div class="card" data-testid="device-values" class:many={values.length > 2}>
    <div class="head">
      <span class="name" title={fullName}>{name}</span>
    </div>
    <button
      type="button"
      class="more"
      aria-haspopup="dialog"
      aria-label={host.t('tile.details', { name: fullName })}
      onclick={() => host.openDetails(values[0].id)}
    >
      <Icon path={appIcons.more} size="1.2rem" />
    </button>
    <ul class="vals">
      {#each values as v (v.id)}
        <li class="item">
          <button type="button" class="val" class:below aria-haspopup="dialog" onclick={() => host.openDetails(v.id)}>
            <span class="vi" aria-hidden="true"><Icon path={v.icon} size="1.15rem" /></span>
            <span class="label" title={v.label}>{v.label}</span>
            <span class="value" class:off={v.unavailable} title={v.unavailable ? '' : v.text}>
              {#if v.unavailable}<span aria-hidden="true">–</span><span class="sr">{host.t('tile.unavailable')}</span>{:else}{v.text}{/if}
            </span>
          </button>
        </li>
      {/each}
    </ul>
  </div>
{/if}

<style>
  .card {
    position: relative;
    box-sizing: border-box;
    height: 100%;
    min-width: 0;
    display: flex;
    flex-direction: column;
    justify-content: space-between;
    gap: var(--space-1);
    padding: var(--space-2) var(--space-3);
    border-radius: inherit;
    background: var(--dash-card-inner, var(--color-surface-raised));
    color: var(--color-text);
    container-type: size;
    overflow: hidden;
  }
  .head {
    min-width: 0;
    padding-right: 1.75rem;
  }
  .name {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    font-size: 0.875rem;
    font-weight: 600;
    line-height: 1.2;
    overflow-wrap: break-word;
    hyphens: manual;
  }
  /* One row high (4.5rem) leaves room for a single line of name next to the values; taller cards let it wrap. */
  @container (max-height: 5.75rem) {
    .name {
      -webkit-line-clamp: 1;
      line-clamp: 1;
    }
  }
  .more {
    position: absolute;
    top: 0;
    right: 0;
    width: 2rem;
    height: 2rem;
    padding: 0;
    display: grid;
    place-items: center;
    border-radius: 0 var(--radius-l) 0 var(--radius-m);
    background: none;
    color: inherit;
    opacity: 0.55;
  }
  .more:hover,
  .more:focus-visible {
    opacity: 1;
    filter: none;
  }
  .more:focus-visible {
    outline-offset: -3px;
  }
  /* Taller than one row: a grid that wraps (as many equal columns as fit, at least 7.5rem each). */
  .vals {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(7.5rem, 1fr));
    gap: var(--space-1) var(--space-4);
    min-width: 0;
    font-variant-numeric: tabular-nums;
  }
  /* One row high: no room for a second row, so the values stay in one row (spread out) and shrink; a value wraps instead of being cut. */
  @container (max-height: 5.75rem) {
    .vals {
      display: flex;
      flex-wrap: nowrap;
      justify-content: flex-start;
    }
    .many .vals {
      justify-content: space-between;
    }
    .vals > .item {
      flex: 0 1 auto;
    }
  }
  .item {
    min-width: 0;
  }
  .val {
    all: unset;
    box-sizing: border-box;
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    justify-content: start;
    align-items: center;
    column-gap: var(--space-2);
    min-width: 0;
    max-width: 100%;
    cursor: pointer;
    border-radius: var(--radius-m);
    -webkit-tap-highlight-color: transparent;
  }
  .val:hover {
    background: color-mix(in srgb, currentColor 5%, transparent);
  }
  .val:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .vi {
    grid-row: 1 / span 2;
    grid-column: 1;
    width: 2rem;
    height: 2rem;
    display: grid;
    place-items: center;
    border-radius: 50%;
    background: color-mix(in srgb, var(--color-text) 7%, transparent);
    color: var(--color-text-muted);
  }
  .label,
  .value {
    grid-column: 2;
    min-width: 0;
  }
  .label {
    grid-row: 1;
    align-self: end;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--color-text-muted);
    font-size: var(--font-size-xs, 0.75rem);
    line-height: 1.15;
  }
  .value {
    grid-row: 2;
    align-self: start;
    /* A value is never cut with "…": if the room is short it wraps. */
    overflow-wrap: break-word;
    font-size: 1.1rem;
    font-weight: 650;
    line-height: 1.15;
  }
  .value.off {
    color: var(--color-text-muted);
    font-weight: 500;
  }
  .below .label {
    grid-row: 2;
    align-self: start;
  }
  .below .value {
    grid-row: 1;
    align-self: end;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
