<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
  import { mdiEyeOff } from '@mdi/js';
  import { currentState, sendCommand } from '$lib/devices';
  import type { SubWidget } from '$lib/dashboards';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import Icon from '../Icon.svelte';
  import type { BoundCapability } from '$lib/widgets/contract';
  import { createHost } from '$lib/widgets/host';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import { states, type CapState as WsCapState } from '$lib/ws';

  /**
   * One info chip of the subheader: the chip surface and the widget
   * component with its own host. The host reaches exactly the capabilities
   * the chip shows or aggregates (`bound`), with their live states; chips
   * send no commands, except "all off" (`lights_off`), which switches off lights
   * that need neither confirmation nor PIN (never a lock or a security relevant one). A chip that fails to render shows "–" instead of
   * breaking the subheader.
   */
  let {
    widget,
    entry,
    bound,
    formFactor,
    onDetails,
    preview = false,
    conditional = false,
    dimmed = false,
    dragging = false,
    selected = false,
    drop = '',
    bar,
    ...rest
  }: {
    widget: SubWidget;
    entry: RegisteredWidget;
    bound: BoundCapability[];
    formFactor: FormFactor;
    onDetails: (capId: string, readOnly: boolean) => void;
    /** Edit mode: the chip is only shown (nothing is sent, no details open, no focus inside). */
    preview?: boolean;
    /** The chip has a visibility condition (a badge says so). */
    conditional?: boolean;
    /** The condition does not hold now (edit mode shows the chip dimmed). */
    dimmed?: boolean;
    /** Edit mode: the chip's floating toolbar (positioned against the chip). */
    bar?: Snippet;
    /** Edit mode: this chip is being dragged / the drop marker stands before or after it. */
    dragging?: boolean;
    /** Edit mode: the chip is selected (its toolbar shows). */
    selected?: boolean;
    drop?: '' | 'before' | 'after';
    /** Event handlers and data attributes for the chip's list item (the editor's drag). */
    [key: string]: unknown;
  } = $props();

  const readOnly = $derived(widget.read_only ?? false);
  const byId = $derived(new Map(bound.map((b) => [b.cap.id, b])));
  // The live states of this chip's capabilities only (the same object while none of them changed).
  let lastLive = new Map<string, WsCapState | undefined>();
  const live = $derived.by(() => {
    const next = new Map(bound.map((b) => [b.cap.id, $states.get(b.cap.id)]));
    const same = next.size === lastLive.size && [...next].every(([id, v]) => lastLive.get(id) === v && lastLive.has(id));
    if (!same) lastLive = next;
    return lastLive;
  });

  /** Only the "all off" chip commands, one capability at a time, never past a confirmation or a PIN. */
  async function runCommand(id: string, name: string, args: Record<string, unknown>) {
    const b = byId.get(id);
    if (preview || widget.type !== 'lights_off' || !b || readOnly || b.cap.level !== 'control' || !(b.cap.commands ?? []).includes(name)) return 'refused' as const;
    if (b.cap.security_relevant || b.cap.require_pin || b.cap.type === 'lock') return 'refused' as const;
    if (currentState(b.cap, live.get(id)).availability === 'unavailable') return 'refused' as const;
    try {
      await sendCommand(id, name, args);
      return 'sent' as const;
    } catch {
      return 'failed' as const;
    }
  }

  const deps = {
    states,
    state(id: string) {
      const b = byId.get(id);
      return b ? currentState(b.cap, live.get(id)) : undefined;
    },
    run: runCommand,
    openDetails: (id: string) => {
      if (!preview) onDetails(id, readOnly);
    }
  };
  // A new host only when the guarded capabilities change (not on every device reload).
  const hostKey = $derived(bound.map((b) => `${b.cap.id}:${b.cap.level}`).join('|'));
  const host = $derived.by(() => {
    void hostKey;
    return untrack(() => createHost(bound, deps));
  });
  $effect(() => {
    const h = host;
    return () => h.dispose();
  });

  const config = $derived(
    widget.config && typeof widget.config === 'object' && !Array.isArray(widget.config) ? widget.config : {}
  );
</script>

<li
  class="chip"
  class:dimmed
  class:conditional
  class:dragging
  class:drop-before={drop === 'before'}
  class:drop-after={drop === 'after'}
  class:editing={!!bar}
  class:selected
  data-widget={widget.id}
  data-type={widget.type}
  {...rest}
>
  <div class="surface" inert={preview}>
    <svelte:boundary>
      <entry.component {config} {bound} size={{ w: 1, h: 1 }} {formFactor} {readOnly} {host} />
      {#snippet failed()}
        <span class="broken" title={t('dashboard.widget_error')}>–</span>
      {/snippet}
    </svelte:boundary>
  </div>
  {#if conditional}
    <span class="cond-badge" title={dimmed ? t('editor.visibility.badge_hidden_hint') : t('editor.visibility.badge_hint')}
      >{#if dimmed}<Icon path={mdiEyeOff} size="0.9em" /> {/if}{t('editor.visibility.badge')}</span
    >
  {/if}
  {#if bar}{@render bar()}{/if}
</li>

<style>
  .chip {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    min-width: 0;
    max-width: 100%;
  }
  .surface {
    display: flex;
    flex: 1 1 auto;
    min-width: 0;
    border-radius: var(--radius-l);
    background: var(--dash-card, var(--color-surface-raised));
    -webkit-backdrop-filter: var(--dash-card-blur, none);
    backdrop-filter: var(--dash-card-blur, none);
    box-shadow: var(--shadow-tile);
  }
  /* Phone and narrow tablet: the chips share each line (no ragged rows); a chip never gets narrower than its icon and a little text. */
  @media (max-width: 40rem) {
    .chip {
      flex: 1 1 auto;
      min-width: min(100%, 8.5rem);
    }
  }
  .chip.dimmed .surface {
    opacity: 0.45;
  }
  /* Edit mode: a conditional chip is marked like a conditional tile. */
  .cond-badge {
    position: absolute;
    bottom: calc(-1 * var(--space-1));
    inset-inline-start: var(--space-2);
    padding: 0 var(--space-2);
    border-radius: 999px;
    background: var(--color-accent-soft);
    color: var(--color-text);
    font-size: var(--font-size-s);
    line-height: 1.4;
    pointer-events: none;
  }
  .chip.dragging {
    opacity: 0.5;
  }
  .chip.drop-before {
    box-shadow: -3px 0 0 0 var(--color-accent);
  }
  .chip.drop-after {
    box-shadow: 3px 0 0 0 var(--color-accent);
  }
  .chip.editing {
    cursor: grab;
    -webkit-user-select: none;
    user-select: none;
    /* Touch: a swipe still scrolls the page; a long press drags. */
    touch-action: pan-y;
    -webkit-touch-callout: none;
  }
  .chip.editing:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .chip.selected .surface {
    box-shadow: 0 0 0 2px var(--color-accent), var(--shadow-tile);
  }
  /* The toolbar (TileTools) shows on the selected chip, as on a tile. */
  .chip.editing:focus-within :global(.tools),
  .chip.selected :global(.tools) {
    display: flex;
  }
  .chip.dragging :global(.tools) {
    display: none;
  }
  @media (hover: hover) {
    .chip.editing:hover :global(.tools) {
      display: flex;
    }
  }
  .broken {
    padding: var(--space-2) var(--space-3);
    color: var(--color-text-muted);
  }
</style>
