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
   */
  let {
    host,
    capId,
    name,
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
    children
  }: {
    host: WidgetHost;
    capId: string;
    name: string;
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
    children?: Snippet;
  } = $props();

  const acts = $derived(!!onprimary && !unavailable && !readOnly);
  const stateText = $derived(unavailable ? [host.t('tile.unavailable'), reason].filter(Boolean).join(' · ') : text);

  function tap() {
    if (acts) onprimary?.();
    else host.openDetails(capId);
  }
</script>

<div
  class="tile"
  class:active={active === true && !unavailable}
  class:unavailable
  data-scale={scale}
  data-active={unavailable || active === undefined ? undefined : String(active)}
  aria-busy={pending || undefined}
>
  <button
    type="button"
    class="face"
    aria-pressed={acts && toggle && active !== undefined ? active : undefined}
    aria-haspopup={acts ? undefined : 'dialog'}
    onclick={tap}
  >
    <span class="inner">
      <span class="sym"><Icon path={icon} size="1.25rem" /></span>
      <span class="body">
        <span class="head">
          <span class="name">{name}</span>
          {#if readOnly}<span class="flag"><Icon path={appIcons.readOnly} size="0.95rem" label={host.t('tile.read_only')} /></span>{/if}
        </span>
        {#if showState || unavailable || pending}
        <span class="state" data-testid="tile-state" title={stateText}>
          {#if unavailable}
            <Icon path={appIcons.unavailable} size="1.05em" />
          {:else if pending}
            <span class="spin"><Icon path={appIcons.pending} size="1.05em" label={host.t('tile.pending')} /></span>
          {/if}
          <span class="text">{stateText}</span>
        </span>
        {/if}
      </span>
    </span>
  </button>
  <button
    type="button"
    class="more"
    aria-haspopup="dialog"
    aria-label={host.t('tile.details', { name })}
    onclick={() => host.openDetails(capId)}
  >
    <Icon path={appIcons.more} size="1.2rem" />
  </button>
  {#if children}<div class="extra">{@render children()}</div>{/if}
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
    background: var(--color-surface-raised);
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
    container-type: size;
    cursor: pointer;
    -webkit-tap-highlight-color: transparent;
  }
  .inner {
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
  .face:hover {
    background: color-mix(in srgb, currentColor 3%, transparent);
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
    overflow-wrap: break-word;
    hyphens: auto;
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
  .text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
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
</style>
