<script lang="ts">
  import { mdiMinus, mdiPlus } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { num, str } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import type { WidgetProps } from '../contract';
  import { labelPosition } from '../display';
  import { climateTinted, tileStyle } from '../ha-widgets';
  import { isReadOnly, tileName, unavailableReason } from './describe';
  import Tile from './Tile.svelte';
  import { roomOf, useSectionRoom } from '../room-name';
  import TileBody from './TileBody.svelte';

  /**
   * `climate`: current temperature and mode; the target is changed with −/+
   * on the tile. One row high: the same card, only flatter (name on one line
   * over a small "actual · mode", "− 22 °C +" with the target big on the
   * right; "Soll" is only the spoken label). Two cells wide: the name on top,
   * − target + in a line below (buttons >= 44 px on a phone). The mode is written out. Tint (every size alike): only with
   * `active_color` set and while it heats (hvac_action "heating", else mode
   * heat below the target); without `active_color` the tile is never tinted.
   * Pill style (`style`: "pill"): one row with −/+ inline, also one row high;
   * `layout` "vertical": symbol above the name. `label_position`: "Soll"
   * above (default) or below the target temperature (not in the pill).
   */
  let props: WidgetProps = $props();
  const host = $derived(props.host);

  const section = useSectionRoom();
  const b = $derived(props.bound[0]);
  const room = $derived(b ? roomOf(section(), b.device) : '');
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const look = $derived(tileStyle(props.config));
  /** One row high (and at least two wide): symbol, name, actual temperature below, − target + on the right. */
  const oneRow = $derived(props.size.h < 2 && !look.pill && !look.vertical);
  /** Two cells wide: name and target only. */
  const tight = $derived(oneRow && props.size.w < 3);
  /** The tile's real width (px, 0 = unknown): a row narrower than STACK_REM (a derived phone or tablet layout) stacks like the two-cell tile. */
  let width = $state(0);
  /** The tile's real height (px, 0 = unknown): the stacked variant (name above, − target + below) needs STACK_MIN_REM, else the row stays one line. */
  let height = $state(0);
  const STACK_REM = 22;
  const STACK_MIN_REM = 4.25;
  const rem = () => (typeof document === 'undefined' ? 16 : parseFloat(getComputedStyle(document.documentElement).fontSize) || 16);
  const roomToStack = $derived(height === 0 || height >= STACK_MIN_REM * rem());
  const stack = $derived(roomToStack && (tight || (oneRow && width > 0 && width < STACK_REM * rem())));
  const heating = $derived(s ? climateTinted(props.config, s.reported) : false);
  const mode = $derived(s ? str(s.reported, 'mode') : undefined);
  const target = $derived(s ? num(s.reported, 'target_temperature') : undefined);
  const now = $derived(s ? num(s.reported, 'current_temperature') : undefined);
  const attr = (k: string, d: number) => Number(b?.cap.attributes[k]) || d;
  const step = $derived(attr('temperature_step', 0.5));
  const minT = $derived(attr('min_temperature', 5));
  const maxT = $derived(attr('max_temperature', 30));
  const deg = (n: number) => `${formatNumber(n, { maximumFractionDigits: 1 })} °C`;
  const modeText = $derived.by(() => {
    if (!mode) return '';
    const k = `climate_modes.${mode}`;
    const l = host.t(k);
    return l === k ? mode : l;
  });
  const text = $derived([now !== undefined ? deg(now) : '–', modeText].filter(Boolean).join(' · '));
  const canSet = $derived(
    !!b && !isReadOnly(props.readOnly, b.cap) && (b.cap.commands ?? []).includes('set_target_temperature') && target !== undefined
  );

  function setTarget(v: number) {
    if (!b) return;
    const value = Math.min(maxT, Math.max(minT, Math.round(v / step) * step));
    void host.command(b.cap.id, 'set_target_temperature', { value }).catch(() => {});
  }
</script>

{#if props.size.h < 2 && !look.pill && (props.size.w < 2 || look.vertical)}
  <Tile {...props} warm={heating} />
{:else if b && s}
  <div class="measure" bind:clientWidth={width} bind:clientHeight={height}>
    <TileBody
      {host}
      capId={b.cap.id}
      name={tileName(b, props.config, room)}
      fullName={tileName(b, props.config)}
      icon={iconPath(typeof props.config.icon === 'string' ? props.config.icon : null, b.cap.display_type)}
      {text}
      showState={props.config.show_state !== false}
      active={undefined}
      pending={s.pending}
      unavailable={s.availability === 'unavailable'}
      reason={unavailableReason(s, host.t)}
      readOnly={isReadOnly(props.readOnly, b.cap)}
      scale={look.pill || oneRow ? 'm' : 'l'}
      pill={look.pill}
      row={oneRow}
      nosym={stack}
      nomore={oneRow}
      {stack}
      wide={props.size.w >= 2}
      accent={look.accent}
      vertical={look.vertical}
      warm={heating}
    >
      {#snippet children()}
        <div class="adjust" class:compact={look.pill || oneRow} class:stack={oneRow} class:tight={stack}>
          {#if canSet && target !== undefined}
            <button
              type="button"
              class="secondary"
              disabled={s.availability === 'unavailable' || target <= minT}
              onclick={() => setTarget(target - step)}
            >
              <Icon path={mdiMinus} size="1.25rem" label={host.t('controls.colder')} />
            </button>
          {/if}
          <span class="target" class:stacked={!look.pill && !oneRow} class:below={labelPosition(props.config) === 'below'}>
            {#if !look.pill}<span class="label" class:sr={oneRow}>{host.t('tile.target')}</span>{/if}
            {target !== undefined ? deg(target) : '–'}
          </span>
          {#if canSet && target !== undefined}
            <button
              type="button"
              class="secondary"
              disabled={s.availability === 'unavailable' || target >= maxT}
              onclick={() => setTarget(target + step)}
            >
              <Icon path={mdiPlus} size="1.25rem" label={host.t('controls.warmer')} />
            </button>
          {/if}
        </div>
      {/snippet}
    </TileBody>
  </div>
{/if}

<style>
  .measure {
    height: 100%;
  }
  .adjust {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .adjust button {
    width: 2.75rem;
    height: 2.75rem;
    padding: 0;
    display: inline-grid;
    place-items: center;
    border-radius: 50%;
  }
  .compact button {
    width: 2.25rem;
    height: 2.25rem;
  }
  /* "Soll" above the number (label_position: below puts it under it); the label comes first in the source, so screen readers read "Soll 22 °C" either way. */
  .target.stacked {
    display: flex;
    flex-direction: column;
    align-items: center;
    line-height: 1.2;
  }
  .target.stacked.below {
    flex-direction: column-reverse;
  }
  .stacked .label {
    margin: 0;
    font-size: var(--font-size-xs, 0.75rem);
  }
  /* The word "Soll" in a row: spoken (it comes first in the source), not shown. */
  .label.sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .compact .target {
    flex: none;
    min-width: 3.2rem;
    font-size: var(--font-size-m);
  }
  /* One row (default style): the target is the big number between − and +. */
  .adjust.stack .target {
    font-size: var(--font-size-l);
    font-weight: 700;
    white-space: nowrap;
  }
  /* Touch: − and + are at least 44 px. */
  @media (pointer: coarse), (max-width: 40rem) {
    .compact button {
      width: 2.75rem;
      height: 2.75rem;
    }
  }
  /* Two cells: the line below the name is − target + over the whole width (the target stays visible). */
  .adjust.tight {
    width: 100%;
    gap: 0;
    justify-content: space-between;
  }
  .adjust.tight button {
    width: 2.75rem;
    height: 2.75rem;
  }
  .adjust.tight .target {
    min-width: 0;
  }
  /* Under 10rem (two small cells) − target + would not fit beside each other: smaller buttons and number. */
  @container tile (max-width: 10rem) {
    .adjust.tight button {
      width: 2.5rem;
      height: 2.5rem;
    }
    .adjust.tight .target {
      font-size: var(--font-size-m);
    }
  }
  /* A narrow row keeps − and + and hides the number visually (it stays readable for screen readers). */
  @container tile (max-width: 14rem) {
    .compact:not(.tight) .target {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      white-space: nowrap;
    }
  }
  .target {
    flex: 1;
    text-align: center;
    white-space: nowrap;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .label {
    color: var(--color-text-muted);
    font-weight: 400;
    font-size: var(--font-size-s);
    margin-right: var(--space-1);
  }
</style>
