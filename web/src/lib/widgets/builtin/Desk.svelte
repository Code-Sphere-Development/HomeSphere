<script lang="ts">
  import Icon from '$lib/components/Icon.svelte';
  import DeskPanel from '$lib/components/controls/DeskPanel.svelte';
  import { deskPick, deskView, detectDesk } from '$lib/desk';
  import { appIcons, iconPath, namedIcon } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { tileStyle } from '../ha-widgets';
  import { isReadOnly, tileName, unavailableReason } from './describe';
  import { roomOf, useSectionRoom } from '../room-name';
  import TileBody from './TileBody.svelte';

  /**
   * `desk`: a height-adjustable desk (a cover of display type desk plus the height, target height and
   * stored positions its device reports, found by name and unit, see $lib/desk; `height_capability_id`,
   * `target_capability_id`, `position_1…4_capability_id` pick them by hand, "none" leaves one out).
   * Two rows or more: the large card: a bar from the lowest to the highest target height filled to the
   * real height that is also the slider for the target, the height, the position reached and the movement,
   * up / stop / down and one key per stored position. One row: symbol, name, "72 cm · Sitzen" and one key to
   * the other position (with two positions), a tap opens the details. `position_1…4_name` name the positions.
   */
  let props: WidgetProps = $props();
  const host = $derived(props.host);

  const cover = $derived(props.bound.find((b) => b.cap.type === 'cover') ?? props.bound[0]);
  const setup = $derived(cover ? detectDesk(props.bound.map((b) => b.cap), cover.cap, deskPick(props.config)) : undefined);
  const stateOf = (id: string) => host.state(id);
  const s = $derived(cover ? host.state(cover.cap.id) : undefined);
  const view = $derived(setup && cover ? deskView(setup, stateOf, props.config, host.t, cover.device.name) : undefined);

  const section = useSectionRoom();
  const room = $derived(cover ? roomOf(section(), cover.device) : '');
  const fullName = $derived(cover ? tileName(cover, props.config) : '');
  const name = $derived(cover ? tileName(cover, props.config, room) : '');
  const look = $derived(tileStyle(props.config));
  const icon = $derived(namedIcon(typeof props.config.icon === 'string' ? props.config.icon : null) ?? iconPath(null, cover?.cap.display_type));
  const unavailable = $derived(s?.availability === 'unavailable');
  const readOnly = $derived(!!cover && isReadOnly(props.readOnly, cover.cap));

  /** Runs a command through the host: 'sent', or why not (the slider springs back). */
  const send = (capId: string, name: string, args: Record<string, unknown> = {}): Promise<string> =>
    host.command(capId, name, args).then(
      () => 'sent',
      () => 'failed'
    );

  // ---- size ------------------------------------------------------------------------------------
  /** The widget's real size (px, 0 = unknown): the layout follows the room it has, not only the grid cells (a tablet's cells are narrow). */
  let width = $state(0);
  let height = $state(0);
  const rem = () => (typeof document === 'undefined' ? 16 : parseFloat(getComputedStyle(document.documentElement).fontSize) || 16);
  /** Narrower than this the large card does not fit its two-row form (bar, movement keys and positions side by side): a tile instead. */
  const DENSE_MIN_REM = 21;
  /** Narrower than this the row tile has no room for the key to the other position. */
  const KEY_MIN_REM = 11;
  /** A name above and "72 cm · Sitzen" with the key in a line below, as the climate tile does when it is narrow (at least STACK_MIN_REM high). */
  const STACK_REM = 22;
  const STACK_MIN_REM = 4.25;
  const large = $derived(props.size.h >= 3 || (props.size.h === 2 && (width === 0 || width >= DENSE_MIN_REM * rem())));
  const oneRow = $derived(props.size.h < 2 && !look.pill && !look.vertical);
  const roomForKey = $derived(width === 0 || width >= KEY_MIN_REM * rem());
  const roomToStack = $derived(height === 0 || height >= STACK_MIN_REM * rem());
  /** The other position: of two, the one that is not reached (the nearest when none is). */
  const other = $derived.by(() => {
    if (!view || !setup?.target || view.positions.length !== 2 || view.scale.mode !== 'length') return undefined;
    if (!roomForKey || readOnly || unavailable || !(setup.target.commands ?? []).includes('set_value') || setup.target.level !== 'control') return undefined;
    let from = view.reached;
    if (from < 0 && view.fill !== undefined) {
      const d = view.positions.map((p) => (p.value === undefined ? Infinity : Math.abs(p.value - (view.fill as number))));
      from = d[0] <= d[1] ? 0 : 1;
    }
    const to = view.positions[from < 0 ? 0 : 1 - from];
    return to.value === undefined ? undefined : to;
  });
  /** Name above, then "72 cm · Sitzen" and the key in one line (see STACK_REM). */
  const stack = $derived(!!other && oneRow && roomToStack && (props.size.w < 3 || (width > 0 && width < STACK_REM * rem())));
  const text = $derived.by(() => {
    if (!view) return '–';
    const reached = view.reached >= 0 ? view.positions[view.reached].name : '';
    return [view.heightText, view.moving ? view.motion : reached].filter(Boolean).join(' · ');
  });
  function goOther() {
    if (!other || !setup?.target || other.value === undefined || !view) return;
    const v = Math.min(view.scale.max, Math.max(view.scale.min, other.value));
    void send(setup.target.id, 'set_value', { value: v });
  }
</script>

{#if cover && setup && view && s}
  <div class="measure" bind:clientWidth={width} bind:clientHeight={height}>
  {#if !large}
      <TileBody
        {host}
        capId={cover.cap.id}
        {name}
        {fullName}
        {icon}
        {text}
        showState={props.config.show_state !== false && !stack}
        active={undefined}
        pending={s.pending}
        {unavailable}
        reason={unavailableReason(s, host.t)}
        readOnly={readOnly && (cover.cap.commands ?? []).length > 0}
        scale="m"
        pill={look.pill}
        row={oneRow && !!other}
        {stack}
        nosym={stack || (look.pill && props.size.w < 3 && !!other)}
        nomore={!!other && (oneRow || look.pill)}
        wide={props.size.w >= 2}
        accent={look.accent}
        vertical={look.vertical}
      >
        {#snippet children()}
          {#if other}
            <div class="go-row" class:stacked={stack}>
              {#if stack && props.config.show_state !== false}<span class="readout" title={text} style:max-width={width > 0 ? `${Math.max(0, width - 6.5 * rem())}px` : undefined}>{text}</span>{/if}
              <button type="button" class="secondary go" aria-label={host.t('widgets.desk.go_to', { name: other.name })} onclick={goOther}>{other.name}</button>
            </div>
          {/if}
        {/snippet}
      </TileBody>
  {:else}
    <div class="card" class:unavailable data-scale={props.size.h >= 4 ? 'roomy' : props.size.h >= 3 ? 'normal' : 'dense'}>
      <DeskPanel
        {setup}
        {stateOf}
        config={props.config}
        t={host.t}
        deviceName={cover.device.name}
        readOnly={props.readOnly}
        density={props.size.h >= 4 ? 'roomy' : props.size.h >= 3 ? 'normal' : 'dense'}
        {send}
      >
        {#snippet head()}
          <button type="button" class="name" title={fullName} aria-haspopup="dialog" onclick={() => host.openDetails(cover.cap.id)}>
            <span class="sym"><Icon path={icon} size="1.1rem" /></span>
            <span class="label">{name}</span>
          </button>
          {#if unavailable}
            <p class="warn">
              <Icon path={appIcons.unavailable} size="1.05em" />{[host.t('tile.unavailable'), unavailableReason(s, host.t)].filter(Boolean).join(' · ')}
            </p>
          {/if}
        {/snippet}
      </DeskPanel>
      <button type="button" class="more" aria-haspopup="dialog" aria-label={host.t('tile.details', { name: fullName })} onclick={() => host.openDetails(cover.cap.id)}>
        <Icon path={appIcons.more} size="1.2rem" />
      </button>
    </div>
  {/if}
  </div>
{/if}

<style>
  .measure {
    height: 100%;
  }
  .go-row {
    box-sizing: border-box;
    width: 100%;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .go-row.stacked {
    justify-content: space-between;
  }
  .readout {
    min-width: 0;
    flex: 1 1 auto;
    font-size: var(--font-size-s);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .go {
    flex: none;
    min-height: 2.75rem;
    padding: 0 var(--space-2);
    border-radius: var(--radius-m);
    font-size: var(--font-size-m);
    white-space: nowrap;
    max-width: 8rem;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .card {
    container-type: inline-size;
    position: relative;
    box-sizing: border-box;
    height: 100%;
    padding: var(--space-4);
    border-radius: inherit;
    background: var(--dash-card-inner, var(--color-surface-raised));
    color: var(--color-text);
  }
  .card[data-scale='dense'] {
    padding: var(--space-3);
  }
  .card.unavailable {
    outline: 1px dashed var(--color-warn);
    outline-offset: -1px;
  }
  .name {
    all: unset;
    box-sizing: border-box;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2rem;
    max-width: 100%;
    padding-right: 2rem;
    cursor: pointer;
    font-size: 0.875rem;
    font-weight: 600;
    line-height: 1.25;
  }
  .name:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
    border-radius: var(--radius-m);
  }
  .sym {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 2rem;
    height: 2rem;
    border-radius: 50%;
    background: color-mix(in srgb, var(--color-text) 7%, transparent);
    color: var(--color-text-muted);
  }
  .label {
    min-width: 0;
    overflow: hidden;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    hyphens: auto;
    overflow-wrap: break-word;
  }
  /* A narrow card (a tablet's cells): the room goes to the name. */
  @container (max-width: 17rem) {
    .sym {
      display: none;
    }
  }
  .warn {
    margin: 0;
    display: flex;
    align-items: center;
    gap: var(--space-1);
    color: var(--color-warn);
    font-weight: 600;
    font-size: var(--font-size-m);
  }
  .more {
    position: absolute;
    top: 0;
    right: 0;
    width: 2.75rem;
    height: 2.75rem;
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
</style>
