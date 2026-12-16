<script lang="ts">
  import { mdiArrowDown, mdiArrowUp, mdiStop } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import type { CapabilityState } from '$lib/devices';
  import { coverCommandLabel } from '$lib/coverKinds';
  import { deskView, formatLength, type DeskSetup, type Translate } from '$lib/desk';
  import Icon from '../Icon.svelte';
  import VerticalSlider from './VerticalSlider.svelte';

  /**
   * The operation of a height-adjustable desk, one component for the large widget and the details
   * dialog: a vertical bar that is also the slider for the target height (the fill is the real height,
   * the marker what is set), the height, the position reached and the movement, up / stop / down and a
   * key per stored position. What the desk does not offer is left out: without a target height the bar
   * sets the cover's position in percent, without either it only shows. `send` runs a command of one
   * of the desk's capabilities and resolves with how it ended ('sent', else it failed or was refused).
   */
  let {
    setup,
    stateOf,
    config = {},
    t,
    deviceName,
    readOnly = false,
    density = 'normal',
    send,
    head
  }: {
    setup: DeskSetup;
    stateOf: (capId: string) => CapabilityState | undefined;
    config?: Record<string, unknown>;
    t: Translate;
    deviceName: string;
    readOnly?: boolean;
    /** How much room there is: two rows ('dense'), three ('normal'), four or more ('roomy'); the details dialog has 'normal' and a bar of its own height. */
    density?: 'dense' | 'normal' | 'roomy';
    send: (capId: string, name: string, args?: Record<string, unknown>) => Promise<unknown>;
    /** Above the height (the widget's name and its "…"). */
    head?: Snippet;
  } = $props();

  const cover = $derived(setup.cover);
  const view = $derived(deskView(setup, stateOf, config, t, deviceName));
  const unavailable = $derived(stateOf(cover.id)?.availability === 'unavailable');
  const may = (cap: { level: string; commands?: string[] } | undefined, cmd: string) =>
    !!cap && !readOnly && cap.level === 'control' && (cap.commands ?? []).includes(cmd);

  const lengthSlider = $derived(view.scale.mode === 'length' && may(setup.target, 'set_value'));
  const percentSlider = $derived(view.scale.mode === 'percent' && may(cover, 'set_position'));
  const operable = $derived(lengthSlider || percentSlider);
  const buttons = $derived(
    [
      { name: 'open', icon: mdiArrowUp },
      { name: 'stop', icon: mdiStop },
      { name: 'close', icon: mdiArrowDown }
    ].filter((c) => may(cover, c.name))
  );
  const showPositions = $derived(lengthSlider && view.positions.length > 0);
  const reachedName = $derived(view.reached >= 0 ? view.positions[view.reached].name : '');
  const sub = $derived([reachedName, view.motion].filter(Boolean).join(' · '));
  const unit = $derived(view.scale.unit);
  const format = (v: number) => `${formatLength(v)} ${unit}`;
  const label = $derived(view.scale.mode === 'length' ? t('widgets.desk.target_height') : t('controls.cover_position'));

  // The big height: the number large, its unit smaller.
  const split = $derived(/^(.*\S)\s(\S+)$/.exec(view.heightText));

  async function commit(v: number): Promise<unknown> {
    if (lengthSlider && setup.target) return send(setup.target.id, 'set_value', { value: v });
    return send(cover.id, 'set_position', { value: v });
  }
  function goTo(value: number | undefined) {
    if (value === undefined || !setup.target) return;
    const v = Math.min(view.scale.max, Math.max(view.scale.min, value));
    void send(setup.target.id, 'set_value', { value: v });
  }
</script>

<div class="desk {density}" data-testid="desk-panel">
  <div class="bar">
    <VerticalSlider
      min={view.scale.min}
      max={view.scale.max}
      step={view.scale.step}
      pageStep={view.scale.mode === 'length' ? 5 : 10}
      value={view.target}
      fill={view.fill}
      disabled={unavailable}
      readonly={!operable}
      {label}
      {format}
      oncommit={operable ? commit : undefined}
    />
  </div>
  <div class="head">
    {@render head?.()}
    <div class="readout">
      <div class="height" data-testid="desk-height">
        {#if split}{split[1]}<span class="unit">{split[2]}</span>{:else}{view.heightText}{/if}
      </div>
      {#if sub}<div class="sub" data-testid="desk-sub">{sub}</div>{/if}
    </div>
  </div>
  {#if buttons.length > 0}
    <div class="moves">
      {#each buttons as c (c.name)}
        <button type="button" class="secondary round" disabled={unavailable} onclick={() => void send(cover.id, c.name)}>
          <Icon path={c.icon} size="1.25rem" label={coverCommandLabel(t, cover.display_type, c.name)} />
        </button>
      {/each}
    </div>
  {/if}
  {#if showPositions}
    <div class="positions">
      {#each view.positions as p (p.cap.id)}
        <button
          type="button"
          class="pos"
          class:reached={p.reached}
          aria-pressed={p.reached}
          title={p.text}
          aria-label={p.text}
          disabled={unavailable || p.value === undefined}
          onclick={() => goTo(p.value)}
          ><span class="n">{p.name}</span>{#if p.value !== undefined}<span class="v">{` · ${formatLength(p.value)}`}</span>{/if}</button
        >
      {/each}
    </div>
  {/if}
</div>

<style>
  /* Three rows: the head with the bar beside it, the movement keys, the positions across. */
  .desk {
    height: 100%;
    min-height: 0;
    container-type: inline-size;
    display: grid;
    grid-template-columns: auto auto minmax(0, 1fr);
    grid-template-rows: minmax(min-content, 1fr) auto auto;
    gap: var(--space-3) var(--space-4);
  }
  .bar {
    grid-column: 1;
    grid-row: 1 / 3;
    min-height: 8rem;
  }
  .head {
    grid-column: 2 / 4;
    grid-row: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    justify-content: center;
    gap: var(--space-1);
  }
  .readout {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .height {
    font-size: 2.25rem;
    font-weight: 700;
    line-height: 1.05;
    letter-spacing: -0.01em;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
  .unit {
    margin-left: 0.25em;
    font-size: 0.4em;
    font-weight: 600;
    color: var(--color-text-muted);
    letter-spacing: 0;
  }
  .sub {
    font-size: var(--font-size-m);
    color: var(--color-text-muted);
  }
  .moves {
    grid-column: 2 / 4;
    grid-row: 2;
    display: flex;
    gap: var(--space-2);
  }
  .round {
    flex: 0 1 3.5rem;
    min-width: 2.75rem;
    min-height: 2.75rem;
    padding: 0;
    display: inline-grid;
    place-items: center;
    border-radius: 999px;
  }
  .positions {
    grid-column: 1 / -1;
    grid-row: 3;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(7.5rem, 1fr));
    gap: var(--space-2);
  }
  .pos {
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border);
    background: var(--color-surface-raised);
    color: var(--color-text);
    font: inherit;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  .pos.reached {
    background: var(--color-on);
    border-color: var(--color-on);
    color: var(--color-on-text);
  }
  .pos:disabled {
    opacity: 0.55;
    cursor: default;
  }
  .pos:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .roomy .height {
    font-size: 3.25rem;
  }

  /* Two rows high: name, then the height with its state beside it, then the movement keys and the positions in one line. */
  .dense {
    gap: var(--space-2) var(--space-3);
    grid-template-rows: minmax(0, 1fr) auto;
  }
  .dense .bar {
    grid-row: 1 / 3;
    min-height: 0;
  }
  .dense .head {
    justify-content: flex-start;
  }
  .dense .readout {
    flex-direction: row;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 var(--space-3);
  }
  .dense .height {
    font-size: 1.75rem;
  }
  .dense .moves {
    grid-column: 2;
    grid-row: 2;
  }
  .dense .round {
    flex: 0 0 2.75rem;
  }
  .dense .positions {
    grid-column: 3;
    grid-row: 2;
    grid-template-columns: repeat(auto-fit, minmax(3.5rem, 1fr));
  }
  .dense .pos {
    padding: 0 var(--space-1);
    font-size: var(--font-size-m);
    white-space: nowrap;
  }
  /* No room for the heights beside the names: they stay in the title and the accessible name. */
  @container (max-width: 24rem) {
    .dense .pos .v {
      display: none;
    }
  }
  @container (max-width: 17rem) {
    .pos .v {
      display: none;
    }
    .positions {
      grid-template-columns: repeat(auto-fit, minmax(4.5rem, 1fr));
    }
  }
</style>
