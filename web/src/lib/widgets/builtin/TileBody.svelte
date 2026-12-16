<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { appIcons } from '$lib/icons';
  import type { WidgetHost } from '../contract';

  /**
   * The face shared by the capability tiles: symbol, name, state text, and
   * the state markers that never rely on colour alone — active: tinted tile
   * + filled symbol + state word (+ aria-pressed for toggles); pending:
   * spinning symbol + label; unavailable: warning symbol + "Nicht verfügbar"
   * + reason + dashed border. Tap: `onprimary`, or the details when there is
   * no simple action (or it is unavailable / read-only). "…" always opens
   * the details overlay (all functions, no page navigation).
   * `pill`: a rounded pill, symbol circle left, name (and state) beside it;
   * with `onlevel` (a dimmable light) a horizontal drag over the pill sets
   * the level (fill behind the content), arrow keys do the same, a tap still
   * toggles. `vertical`: symbol above the name. `warm`: heating highlight.
   */
  let {
    host,
    capId,
    name,
    fullName,
    icon,
    text,
    active,
    pending = false,
    unavailable = false,
    reason = '',
    readOnly = false,
    toggle = false,
    onprimary,
    scale = 'm',
    showState = true,
    pill = false,
    vertical = false,
    warm = false,
    accent = 'amber',
    row = false,
    stack = false,
    nosym = false,
    nomore = false,
    wide = false,
    showLevel = false,
    level,
    onlevel,
    levelLabel = '',
    children
  }: {
    host: WidgetHost;
    capId: string;
    name: string;
    /** The whole name when `name` is shortened for display (the room left out): title, details label and accessible name. Default: `name`. */
    fullName?: string;
    icon: string;
    text: string;
    active: boolean | undefined;
    pending?: boolean;
    unavailable?: boolean;
    reason?: string;
    readOnly?: boolean;
    /** The primary action switches on/off: the tile is a toggle button (aria-pressed). */
    toggle?: boolean;
    onprimary?: () => void;
    /** Size of the state text: l with more room (h ≥ 2), xl for a measured value. */
    scale?: 'm' | 'l' | 'xl';
    /** false: no state line (the state is still shown while pending or unavailable). */
    showState?: boolean;
    /** Rounded pill look (see above). */
    pill?: boolean;
    /** Symbol above the name instead of beside it. */
    vertical?: boolean;
    /** Warm accent (a thermostat that is heating). */
    warm?: boolean;
    /** Colour of the active state (`active_color`); amber is the default look. */
    accent?: string;
    /** One-row layout (symbol, name, trailing controls) in the normal tile look: the frame keeps its corners, the "…" sits top right with room reserved for it. */
    row?: boolean;
    /** With `row` and two cells: name above, the controls (children) in a line below instead of beside it; the state line is only spoken. */
    stack?: boolean;
    /** Hide the symbol circle (a very narrow row needs the room). */
    nosym?: boolean;
    /** Hide the "…" button (details stay reachable by long press / context menu and keyboard focus). */
    nomore?: boolean;
    /** The tile spans two grid cells or more (from the grid, not from the pixel width): its name stays on one line. */
    wide?: boolean;
    /** Show the level as a fill without making it adjustable (no drag, no arrow keys). */
    showLevel?: boolean;
    /** The level 0..100 behind the pill (with onlevel: dragging or arrow keys sets it). */
    level?: number;
    onlevel?: (value: number) => void;
    /** Spoken name of the level ("Helligkeit"). */
    levelLabel?: string;
    children?: Snippet;
  } = $props();

  const whole = $derived(fullName || name);
  const acts = $derived(!!onprimary && !unavailable && !readOnly);
  /** A value stays with its unit when the line wraps ("21,5 °C", "70 %"): a no-break space between number and unit. */
  const glue = (v: string) => v.replace(/(\d) (?=[°%a-zA-Zµ])/g, '$1 ');
  const stateText = $derived(unavailable ? [host.t('tile.unavailable'), reason].filter(Boolean).join(' · ') : glue(text));

  /** A pill narrower than this (tile width, rem) hides its "…" button: the text opens the details, the symbol switches (CSS: `@container tile (max-width: 14.25rem)`). */
  const COMPACT_REM = 14.25;
  let tileEl: HTMLElement | undefined = $state();
  let symEl: HTMLElement | undefined = $state();

  /**
   * Whether this tap lands on the text of a compact pill (not on the symbol side): the details open instead of the primary action.
   * Only a real pointer click counts (detail > 0): Enter/Space on the focused face still acts, the details stay reachable by the "…"
   * button (focusable, shown on focus), long press and context menu. Unknown widths (0, e.g. no layout) keep the old behaviour.
   */
  function onText(e: MouseEvent): boolean {
    if (!acts || !pill || vertical || row || nomore || !tileEl || !symEl || e.detail === 0) return false;
    const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
    const width = tileEl.getBoundingClientRect().width;
    const sym = symEl.getBoundingClientRect();
    if (width <= 0 || width >= COMPACT_REM * rem || sym.width === 0) return false;
    // the symbol side: from the pill's edge to a little beyond the symbol circle
    const rtl = getComputedStyle(tileEl).direction === 'rtl';
    return rtl ? e.clientX < sym.left - 8 : e.clientX > sym.right + 8;
  }

  function tap(e: MouseEvent) {
    if (suppressTap) {
      suppressTap = false;
      return;
    }
    if (acts && !onText(e)) onprimary?.();
    else host.openDetails(capId);
  }

  // --- level (dimmable pill): drag sideways or arrow keys -----------------------------------
  const canLevel = $derived(level !== undefined && !!onlevel && !unavailable && !readOnly);
  /** Movement (px) before a press counts as a drag, and the share of vertical movement that still is one (a swipe up/down scrolls). */
  const DRAG_THRESHOLD = 10;
  let press: { id: number; x: number; y: number; from: number; width: number; dragging: boolean } | null = null;
  let suppressTap = false;
  /** The level being set (drag or keys) until the device reports it (or a timeout). */
  let held = $state<number | undefined>();
  let heldTimer: ReturnType<typeof setTimeout> | undefined;
  let keyTimer: ReturnType<typeof setTimeout> | undefined;
  const shown = $derived(held ?? level ?? 0);
  const clamp = (v: number) => Math.min(100, Math.max(0, Math.round(v)));

  /** Holds the level while a drag or key press is on (it must not expire under the finger). */
  function hold(v: number) {
    held = v;
    clearTimeout(heldTimer);
  }
  /** After the command is sent: the held level yields to the reported one at the latest after 2.5 s. */
  function release() {
    clearTimeout(heldTimer);
    heldTimer = setTimeout(() => (held = undefined), 2500);
  }
  // The device reported a level: the held value has done its job.
  $effect(() => {
    void level;
    held = undefined;
  });
  $effect(() => () => {
    clearTimeout(heldTimer);
    clearTimeout(keyTimer);
  });

  function down(e: PointerEvent) {
    if (!canLevel || (e.pointerType === 'mouse' && e.button !== 0)) return;
    const w = (e.currentTarget as HTMLElement).getBoundingClientRect().width;
    press = { id: e.pointerId, x: e.clientX, y: e.clientY, from: shown, width: Math.max(1, w), dragging: false };
  }
  function move(e: PointerEvent) {
    if (!press || e.pointerId !== press.id) return;
    const dx = e.clientX - press.x;
    const dy = e.clientY - press.y;
    if (!press.dragging) {
      if (Math.abs(dx) < DRAG_THRESHOLD && Math.abs(dy) < DRAG_THRESHOLD) return;
      if (Math.abs(dy) > Math.abs(dx)) {
        press = null; // vertical: the page scrolls
        return;
      }
      press.dragging = true;
      try {
        (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
      } catch {
        // a synthetic or already ended pointer: dragging still works over the pill
      }
    }
    hold(clamp(press.from + (dx / press.width) * 100));
  }
  function up(e: PointerEvent) {
    if (!press || e.pointerId !== press.id) return;
    const dragged = press.dragging;
    press = null;
    if (!dragged) return;
    suppressTap = true; // the click that follows the release must not toggle
    setTimeout(() => (suppressTap = false), 80);
    if (held !== undefined) {
      onlevel?.(held);
      release();
    }
  }
  function cancel() {
    press = null;
    held = undefined;
  }
  function key(e: KeyboardEvent) {
    if (!canLevel || e.altKey || e.ctrlKey || e.metaKey) return;
    const dir = e.key === 'ArrowRight' || e.key === 'ArrowUp' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowDown' ? -1 : 0;
    if (!dir) return;
    e.preventDefault();
    hold(clamp(shown + dir * (e.shiftKey ? 1 : 5)));
    clearTimeout(keyTimer);
    keyTimer = setTimeout(() => {
      if (held === undefined) return;
      onlevel?.(held);
      release();
    }, 400);
  }
  const levelText = $derived(`${shown} %`);
</script>

<div
  class="tile"
  class:pill={pill || row}
  class:row
  class:stack
  class:vertical
  class:nosym
  class:nomore
  class:wide
  bind:this={tileEl}
  class:stateless={!(showState || unavailable || pending)}
  class:warm={warm && !unavailable}
  class:active={active === true && !unavailable}
  class:unavailable
  data-scale={scale}
  data-accent={accent === 'amber' ? undefined : accent}
  data-active={unavailable || active === undefined ? undefined : String(active)}
  aria-busy={pending || undefined}
>
  <button
    type="button"
    class="face"
    class:leveled={canLevel}
    onpointerdown={down}
    onpointermove={move}
    onpointerup={up}
    onpointercancel={cancel}
    onkeydown={key}
    oncontextmenu={pill || row ? (e) => (e.preventDefault(), host.openDetails(capId)) : undefined}
    aria-keyshortcuts={canLevel ? 'ArrowLeft ArrowRight' : undefined}
    aria-pressed={acts && toggle && active !== undefined ? active : undefined}
    aria-haspopup={acts ? undefined : 'dialog'}
    onclick={tap}
  >
    {#if canLevel || (showLevel && level !== undefined && !unavailable)}<span class="fill" class:live={held !== undefined} style:width="{shown}%" aria-hidden="true"></span>{/if}
    {#if canLevel && held !== undefined}<span class="sr" role="status">{levelLabel} {levelText}</span>{/if}
    <span class="inner">
      <span class="sym" bind:this={symEl}><Icon path={icon} size="1.25rem" /></span>
      <span class="body">
        <span class="head">
          <span class="name" title={whole} aria-hidden={whole !== name ? 'true' : undefined}>{name}</span>
          {#if whole !== name}<span class="sr">{whole}</span>{/if}
          {#if readOnly}<span class="flag"><Icon path={appIcons.readOnly} size="0.95rem" label={host.t('tile.read_only')} /></span>{/if}
        </span>
        {#if showState || unavailable || pending}
        <span class="state" data-testid="tile-state" title={stateText}>
          {#if unavailable}
            <Icon path={appIcons.unavailable} size="1.05em" />
          {:else if pending}
            <span class="spin"><Icon path={appIcons.pending} size="1.05em" label={host.t('tile.pending')} /></span>
          {/if}
          <span class="text">{held !== undefined && !unavailable ? levelText : stateText}</span>
        </span>
        {/if}
      </span>
    </span>
  </button>
  <button
    type="button"
    class="more"
    aria-haspopup="dialog"
    aria-label={host.t('tile.details', { name: whole })}
    onclick={() => host.openDetails(capId)}
  >
    <Icon path={appIcons.more} size="1.2rem" />
  </button>
  {#if children}<div class="extra" class:trail={pill || row}>{@render children()}</div>{/if}
</div>

<style>
  /*
   * One row high: symbol left, name above the state. Taller (≥ 8rem): the
   * symbol on top, name and state at the bottom. The face (the space left
   * beside a widget's extra controls) is the size container, so the layout
   * follows the room the face really has.
   */
  .tile {
    position: relative;
    height: 100%;
    display: flex;
    flex-direction: column;
    border-radius: inherit;
    /* the frame paints the card (translucent on a dashboard background) */
    background: var(--dash-card-inner, var(--color-surface-raised));
    color: var(--color-text);
    transition:
      background-color 0.15s,
      box-shadow 0.15s;
  }
  .face {
    all: unset;
    box-sizing: border-box;
    flex: 1 1 auto;
    min-height: 2.75rem;
    min-width: 0;
    display: block;
    position: relative;
    container-type: size;
    cursor: pointer;
    -webkit-tap-highlight-color: transparent;
  }
  /* Horizontal drags are ours (level), vertical swipes still scroll the page. */
  .face.leveled {
    touch-action: pan-y;
    overflow: hidden;
    user-select: none;
  }
  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    background: color-mix(in srgb, var(--color-on) 38%, transparent);
    transition: width 0.2s;
    pointer-events: none;
  }
  .fill.live {
    transition: none;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .inner {
    position: relative;
    box-sizing: border-box;
    height: 100%;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: var(--space-3);
  }
  @container (min-height: 8rem) {
    .inner {
      flex-direction: column;
      align-items: stretch;
      justify-content: space-between;
      padding: var(--space-4);
    }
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
  .face:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: -3px;
    border-radius: var(--radius-l);
  }
  /*
   * Hover lights the whole tile, also the part with a widget's extra controls
   * (the thermostat's − / +, a cover's buttons), not only the face: a layer
   * over the card, under the content. Only where a pointer can hover, so a
   * touch does not leave it stuck.
   */
  .tile::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: color-mix(in srgb, currentColor 3%, transparent);
    opacity: 0;
    transition: opacity 0.15s;
    pointer-events: none;
  }
  @media (hover: hover) {
    .tile:hover::before {
      opacity: 1;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .tile::before {
      transition: none;
    }
  }
  .face:active {
    background: color-mix(in srgb, currentColor 7%, transparent);
  }
  .sym {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 2.25rem;
    height: 2.25rem;
    border-radius: 50%;
    background: color-mix(in srgb, var(--color-text) 7%, transparent);
    color: var(--color-text-muted);
    transition:
      background-color 0.15s,
      color 0.15s;
  }
  .body {
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  /* the name keeps clear of the "…" button; the state below may use the full width */
  .head {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    min-width: 0;
    padding-right: 1.5rem;
  }
  /* Up to two lines: similar names ("Küchen AW Sensor · Occupancy 1") stay apart. */
  .name {
    min-width: 0;
    font-size: 0.875rem;
    font-weight: 600;
    line-height: 1.25;
    overflow: hidden;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    /* Breaks between words; a single word that does not fit the line is hyphenated properly (the document language decides the
       syllables: "Bewegungs-melder"), and only as a last resort cut anywhere. */
    hyphens: auto;
    /* ...but a word of up to 10 letters ("Stehlampe") moves to the next line whole instead of being split. */
    hyphenate-limit-chars: 11 4 4;
    overflow-wrap: anywhere;
  }
  .flag {
    flex: none;
    color: var(--color-text-muted);
    display: inline-flex;
  }
  .state {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    min-width: 0;
    font-size: var(--font-size-m);
    font-weight: 500;
    line-height: 1.25;
    color: var(--color-text-muted);
    font-variant-numeric: tabular-nums;
  }
  [data-scale='l'] .state {
    font-size: var(--font-size-l);
    font-weight: 600;
    color: var(--color-text);
  }
  [data-scale='xl'] .state {
    font-size: var(--font-size-value);
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--color-text);
  }
  @container (min-height: 8rem) {
    [data-scale='xl'] .state {
      font-size: var(--font-size-xl);
    }
  }
  /* The state is never cut with "…": it wraps ("Nicht verfügbar · Keine Antwort"). */
  .text {
    min-width: 0;
    overflow-wrap: break-word;
  }
  .spin {
    display: inline-flex;
    animation: spin 1.2s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .spin {
      animation: none;
    }
  }
  /* Active: a warm tint like a lit lamp, the symbol filled, the word says it too. */
  .active {
    background: var(--color-on-soft);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--color-on) 55%, transparent);
  }
  .active .sym {
    background: var(--color-on);
    color: var(--color-on-text);
  }
  .active .state {
    color: var(--color-text);
    font-weight: 600;
  }
  .unavailable {
    background: var(--color-surface);
    color: var(--color-text-muted);
    outline: 1px dashed var(--color-warn);
    outline-offset: -1px;
  }
  .unavailable .state {
    color: var(--color-warn);
  }
  .extra:empty {
    display: none;
  }
  .extra {
    padding: 0 var(--space-3) var(--space-3);
    min-width: 0;
  }
  /* A single cell: no symbol (the tint of an active tile still shows it), name and state share the room. */
  @container (max-width: 8rem) and (max-height: 8rem) {
    .inner {
      padding: var(--space-2) var(--space-3);
      gap: var(--space-2);
    }
    .sym {
      display: none;
    }
    .name {
      font-size: var(--font-size-s);
    }
    .state {
      font-size: var(--font-size-m);
    }
    [data-scale='xl'] .state {
      font-size: var(--font-size-l);
    }
  }

  /* ---- active_color: the accent of the active state (tint, border, fill and symbol circle) ---- */
  .tile[data-accent='accent'] {
    --color-on: var(--color-accent);
    --color-on-text: var(--color-accent-text);
    --color-on-soft: var(--color-accent-soft);
  }
  .tile[data-accent='blue'] {
    --accent-tile: var(--color-tile-blue);
  }
  .tile[data-accent='green'] {
    --accent-tile: var(--color-tile-green);
  }
  .tile[data-accent='red'] {
    --accent-tile: var(--color-tile-red);
  }
  .tile[data-accent='purple'] {
    --accent-tile: var(--color-tile-violet);
  }
  .tile[data-accent='orange'] {
    --accent-tile: var(--color-tile-orange);
  }
  /* Colour tiles carry a white symbol (>= 3:1); the tint stays light enough for the normal text colour. */
  .tile[data-accent]:not([data-accent='accent']) {
    --color-on: var(--accent-tile);
    --color-on-text: var(--color-tile-icon);
    --color-on-soft: color-mix(in srgb, var(--accent-tile) 22%, var(--color-surface-raised));
  }

  /* ---- warm: a thermostat that is heating (accent border and tint, the word says it too) ---- */
  .warm {
    background: color-mix(in srgb, var(--color-tile-orange) 14%, var(--dash-card-inner, var(--color-surface-raised)));
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--color-tile-orange) 60%, transparent);
  }
  .tile.warm[data-accent] {
    background: color-mix(in srgb, var(--color-on) 14%, var(--dash-card-inner, var(--color-surface-raised)));
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--color-on) 60%, transparent);
  }
  .tile.warm[data-accent] .sym {
    background: var(--color-on);
    color: var(--color-on-text);
  }
  .warm .sym {
    background: var(--color-tile-orange);
    color: var(--color-tile-icon);
  }

  /* ---- vertical: symbol above the name ---- */
  .vertical .inner {
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-1);
    padding: var(--space-2) var(--space-3);
    text-align: center;
  }
  .vertical .body {
    align-items: center;
    max-width: 100%;
  }
  .vertical .head {
    padding-right: 0;
    justify-content: center;
  }
  .vertical .state {
    justify-content: center;
  }
  @container (max-height: 5.5rem) {
    .vertical .sym {
      width: 1.75rem;
      height: 1.75rem;
    }
    .vertical .state {
      display: none;
    }
    .vertical .name {
      -webkit-line-clamp: 1;
      line-clamp: 1;
      font-size: var(--font-size-s);
    }
  }

  /* ---- pill: rounded, symbol circle left, one line of name over the state ---- */
  .pill {
    flex-direction: row;
    align-items: stretch;
    border-radius: inherit;
  }
  .pill .face {
    border-radius: inherit;
    overflow: hidden;
  }
  .pill .face:focus-visible {
    border-radius: inherit;
  }
  .pill .inner {
    gap: var(--space-2);
    padding: var(--space-2) var(--space-1) var(--space-2) var(--space-2);
  }
  .pill:not(.vertical) .inner {
    flex-direction: row;
    align-items: center;
    justify-content: flex-start;
  }
  /* the single-cell rule above hides the symbol of a small tile; a pill keeps it until it is really narrow (below) */
  .pill:not(.vertical) .sym {
    display: inline-grid;
  }
  .pill .head {
    padding-right: 0;
  }
  /* Up to two lines (breaks at word boundaries, hyphenation only as a last resort: the rule of .name): two pills like
     "Wohnzimmer Stehlampe links / rechts" stay apart. A vertical pill keeps one line. */
  .pill .name {
    -webkit-line-clamp: 1;
    line-clamp: 1;
  }
  .pill:not(.vertical) .name {
    -webkit-line-clamp: 2;
    line-clamp: 2;
  }
  /* A tile of about two cells on a phone: a little less padding and a smaller symbol, so a name like "Klimasensor" fits on its line. */
  @container (max-width: 12rem) and (max-height: 7.99rem) {
    .inner {
      padding: var(--space-1) var(--space-2);
      gap: var(--space-2);
    }
    .sym {
      width: 2rem;
      height: 2rem;
    }
    .head {
      padding-right: 1.2rem;
    }
    /* A name of two lines over a state of two lines ("Bewegungsmelder Flur" / "Bewegung erkannt") must still fit the one-row tile. */
    .name {
      font-size: 0.8125rem;
      line-height: 1.2;
    }
    [data-scale='m'] .state {
      font-size: var(--font-size-s);
      line-height: 1.2;
    }
  }
  /* The "…" sits closer to the corner on such a tile (its hit area stays), so the name can use the room next to it. */
  @container tile (max-width: 12rem) {
    .tile:not(.pill) .more {
      justify-items: end;
      padding-right: 0.375rem;
    }
  }
  .nosym .sym {
    display: none !important;
  }
  /* A narrow pill (about two cells): the "…" gives way to the name. The text opens the details (see onText), the symbol switches;
     the button stays in the tab order, appears on keyboard focus and keeps its accessible name ("Details zu …"). */
  @container tile (max-width: 14.25rem) {
    .pill:not(.vertical):not(.row) .more {
      position: absolute;
      top: 0;
      right: 0;
      margin: 0;
      opacity: 0;
      pointer-events: none;
    }
    .pill:not(.vertical):not(.row) .more:focus-visible {
      opacity: 1;
      pointer-events: auto;
    }
    .pill:not(.vertical):not(.row) .inner {
      padding-right: var(--space-2);
    }
  }
  /* A tight row (two cells): the "…" gives way to the controls (keyboard focus and long press still reach it). */
  .tile.nomore .more {
    position: absolute;
    top: 0;
    right: 0;
    margin: 0;
    opacity: 0;
    pointer-events: none;
  }
  .tile.nomore .more:focus-visible {
    opacity: 1;
    pointer-events: auto;
  }
  /* The tight row keeps its name and state line however narrow the face gets (the generic narrow-pill rules would centre and hide them). */
  @container (max-width: 5.5rem) {
    .nosym.pill:not(.vertical) .inner {
      justify-content: flex-start;
      padding: var(--space-2) var(--space-1) var(--space-2) var(--space-2);
    }
    .nosym.pill:not(.vertical) .state {
      display: flex;
    }
  }
  /* the "…" sits in the pill's row, small; the face leaves it room */
  .pill .more {
    position: static;
    align-self: center;
    flex: none;
    width: 1.75rem;
    height: 1.75rem;
    margin-right: var(--space-2);
    border-radius: 50%;
  }
  .pill.vertical .more {
    position: absolute;
    top: var(--space-1);
    right: var(--space-1);
    margin: 0;
  }
  .pill .extra.trail {
    flex: none;
    display: flex;
    align-items: center;
    padding: 0 var(--space-1) 0 0;
  }
  /* Narrow tile (one grid cell): the "…" gives way (reachable by keyboard focus and long press). */
  @container tile (max-width: 7rem) {
    .pill:not(.vertical) .more {
      position: absolute;
      top: 0;
      right: 0;
      margin: 0;
      opacity: 0;
      pointer-events: none;
    }
    .pill:not(.vertical) .more:focus-visible {
      opacity: 1;
      pointer-events: auto;
    }
  }
  /* ---- row: a one-row tile in the normal look (not a pill): the "…" stays top right like on every tile, the controls leave it room ---- */
  .pill.row .more {
    position: absolute;
    top: 0;
    right: 0;
    /* hit area 2rem (32px, above the 24px WCAG minimum) = the room the controls reserve on the right */
    width: 2rem;
    height: 2rem;
    margin: 0;
    border-radius: 0 var(--radius-l) 0 var(--radius-m);
  }
  .pill.row:not(.nomore) .extra.trail {
    padding-right: 2rem;
  }
  /* ---- row: one line of name (the room is the width), one small line of state ---- */
  .pill.row:not(.vertical) .name {
    -webkit-line-clamp: 1;
    line-clamp: 1;
  }
  .pill.row .state {
    font-size: var(--font-size-s);
  }
  .pill.row .state .text {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  /* A row of less than 26rem (a phone, or four cells on a small desktop): the symbol gives way, the name takes the room. */
  @container tile (max-width: 26rem) {
    .pill.row:not(.vertical) .sym {
      display: none;
    }
  }
  /* ---- stack (two cells): name on top, the controls in a line below ---- */
  .tile.pill.stack {
    flex-direction: column;
  }
  .stack .face {
    flex: 1 1 0;
    min-height: 0;
  }
  .stack .inner,
  .nosym.stack .inner {
    padding: 0.25rem var(--space-2) 0;
    align-items: center;
  }
  /* The stacked tile must fit one grid row (4.5rem): name line + 44 px buttons + these paddings stay below it. */
  .stack .name {
    line-height: 1.2;
  }
  .stack .state {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .tile.pill.stack .extra.trail {
    padding: 0 var(--space-1) 0.125rem;
  }
  /* A pill tall enough and without a state line: the name may take two lines (smaller when narrow). */
  @container (min-height: 3.25rem) {
    .pill.stateless:not(.vertical) .name {
      -webkit-line-clamp: 2;
      line-clamp: 2;
    }
  }
  @container (max-width: 9rem) {
    .pill:not(.vertical) .name {
      font-size: var(--font-size-s);
    }
  }
  /* Narrow pill (one grid cell): without room for a row the symbol moves above the name when the pill is tall, else it gives way. */
  @container (max-width: 5.5rem) {
    .pill:not(.vertical) .inner {
      justify-content: center;
      padding: var(--space-2);
    }
    .pill:not(.vertical) .state {
      display: none;
    }
    .pill:not(.vertical) .sym {
      display: none;
    }
  }
  @container (max-width: 5.5rem) and (min-height: 4rem) {
    .pill:not(.vertical) .inner {
      flex-direction: column;
      gap: var(--space-1);
      padding: var(--space-1) var(--space-2);
    }
    .pill:not(.vertical) .sym {
      display: inline-grid;
      width: 1.75rem;
      height: 1.75rem;
    }
    .pill:not(.vertical) .body {
      max-width: 100%;
      align-items: center;
      text-align: center;
    }
    .pill:not(.vertical) .head {
      justify-content: center;
    }
    .pill.stateless:not(.vertical) .name {
      -webkit-line-clamp: 1;
      line-clamp: 1;
    }
  }
</style>
