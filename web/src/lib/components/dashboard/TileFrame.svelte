<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import { currentState } from '$lib/devices';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import type { WidgetV2 } from '$lib/layout';
  import type { BoundCapability } from '$lib/widgets/contract';
  import CustomWidget from '$lib/widgets/CustomWidget.svelte';
  import { createHost } from '$lib/widgets/host';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import { states, type CapState as WsCapState } from '$lib/ws';
  import { CommandFlow } from '../controls/command-flow.svelte';
  import CommandDialogs from '../controls/CommandDialogs.svelte';
  import Icon from '../Icon.svelte';
  import { displayName } from '$lib/text';

  /**
   * One placed widget: its grid cell (CSS grid-area from x/y/w/h), the tile
   * surface, the widget component with its own host, and the command
   * dialogs and errors of its capabilities.
   * A widget that fails to render shows a notice instead of breaking the grid.
   */
  let {
    widget,
    entry,
    bound,
    formFactor,
    onDetails,
    preview = false
  }: {
    widget: WidgetV2 & { x: number; y: number };
    entry: RegisteredWidget;
    bound: BoundCapability[];
    formFactor: FormFactor;
    onDetails: (capId: string, readOnly: boolean) => void;
    /** Only shows the widget (the "add widget" dialog): nothing is sent, no details open, no camera stream starts. */
    preview?: boolean;
  } = $props();

  const readOnly = $derived(widget.read_only ?? false);
  const byId = $derived(new Map(bound.map((b) => [b.cap.id, b])));
  // The live states of this widget's capabilities only: the same object while
  // none of them changed, so a message for another tile does not touch this one.
  let lastLive = new Map<string, WsCapState | undefined>();
  const live = $derived.by(() => {
    const next = new Map(bound.map((b) => [b.cap.id, $states.get(b.cap.id)]));
    const same = next.size === lastLive.size && [...next].every(([id, v]) => lastLive.get(id) === v && lastLive.has(id));
    if (!same) lastLive = next;
    return lastLive;
  });
  // One command path per capability, created on its first command.
  const flows = new SvelteMap<string, { flow: CommandFlow; name: string }>();
  // A dialog open when the tile goes away ends as cancelled (host.command settles).
  onDestroy(() => {
    for (const { flow } of flows.values()) flow.dispose();
  });

  function blocked(id: string): boolean {
    const b = byId.get(id);
    if (!b) return true;
    return preview || readOnly || b.cap.level !== 'control' || currentState(b.cap, live.get(id)).availability === 'unavailable';
  }

  function flowFor(id: string): CommandFlow {
    const have = flows.get(id);
    if (have) return have.flow;
    let last = byId.get(id)!.cap;
    const flow = new CommandFlow(
      () => (last = byId.get(id)?.cap ?? last),
      () => live.get(id),
      () => blocked(id)
    );
    flows.set(id, { flow, name: byId.get(id)!.cap.name || displayName(byId.get(id)!.device.name) });
    return flow;
  }

  const deps = {
    states,
    state(id: string) {
      const b = byId.get(id);
      if (!b) return undefined;
      const s = currentState(b.cap, live.get(id));
      return flows.get(id)?.flow.pending ? { ...s, pending: true } : s;
    },
    // A preview never reaches the command path (no flow, no dialogs), opens no details and plays no stream.
    run: (id: string, name: string, args: Record<string, unknown>) =>
      preview ? Promise.resolve('refused' as const) : flowFor(id).run(name, args),
    openDetails: (id: string) => {
      if (!preview) onDetails(id, readOnly);
    },
    get openStream() {
      return preview ? () => null : undefined;
    }
  };
  // The host only changes with the capabilities it guards (ids, levels,
  // types): reloading the devices gives new `bound` objects, which must not
  // restart what a widget runs through the host (camera stream, history).
  const hostKey = $derived(bound.map((b) => `${b.cap.id}:${b.cap.level}:${b.cap.type}`).join('|'));
  const host = $derived.by(() => {
    void hostKey;
    return untrack(() => createHost(bound, deps));
  });
  // What a replaced or removed host left open (subscriptions, streams) ends with it.
  $effect(() => {
    const h = host;
    return () => h.dispose();
  });

  const config = $derived(
    widget.config && typeof widget.config === 'object' && !Array.isArray(widget.config)
      ? (widget.config as Record<string, unknown>)
      : {}
  );
  const size = $derived({ w: widget.w, h: widget.h });
  const bare = $derived(widget.type === 'spacer');
  // Pill style of the tile family: the frame itself is rounded into a pill (a vertical pill into a soft card).
  const pill = $derived(config.style === 'pill' && ['tile', 'light', 'climate', 'group'].includes(widget.type));
  const pillVertical = $derived(pill && config.layout === 'vertical');
  const messages = $derived([...flows.values()].filter(({ flow }) => flow.error || flow.notice));
</script>

<div
  class="frame"
  class:bare
  class:pill
  class:pill-vertical={pillVertical}
  style:grid-area="{widget.y + 1} / {widget.x + 1} / span {widget.h} / span {widget.w}"
  data-widget={widget.id}
  data-type={widget.type}
>
  <svelte:boundary>
    {#if entry.element}
      <CustomWidget element={entry.element} sandbox={entry.sandbox} {config} {bound} {size} {formFactor} {readOnly} {host} />
    {:else}
      <entry.component {config} {bound} {size} {formFactor} {readOnly} {host} />
    {/if}
    {#snippet failed()}
      <p class="broken" role="status"><Icon path={appIcons.unavailable} size="1.1em" />{t('dashboard.widget_error')}</p>
    {/snippet}
  </svelte:boundary>

  {#each messages as { flow } (flow)}
    <p class="message" class:error={!!flow.error} role={flow.error ? 'alert' : 'status'}>
      <span>{flow.error ? t('tile.failed', { error: flow.error }) : flow.notice}</span>
      <button
        type="button"
        class="link"
        onclick={() => {
          flow.error = '';
          flow.notice = '';
        }}>{t('common.close')}</button
      >
    </p>
  {/each}
</div>

{#each [...flows.values()] as { flow, name } (flow)}
  <CommandDialogs {flow} {name} />
{/each}

<style>
  .frame {
    position: relative;
    min-width: 0;
    min-height: 0;
    border-radius: var(--radius-l);
    /* On a dashboard background (page): half-transparent with a blur, see --dash-card. */
    background: var(--dash-card, var(--color-surface-raised));
    -webkit-backdrop-filter: var(--dash-card-blur, none);
    backdrop-filter: var(--dash-card-blur, none);
    box-shadow: var(--shadow-tile);
    overflow: hidden;
    /* The tile's own size is the container of the widget inside: widgets adapt with @container tile (...)
       (the grid row gives the frame a definite size, so size containment is safe). */
    container: tile / size;
  }
  .frame.pill {
    border-radius: 999px;
  }
  .frame.pill-vertical {
    border-radius: 1.75rem;
  }
  .frame.bare {
    background: none;
    box-shadow: none;
  }
  .broken {
    margin: 0;
    height: 100%;
    padding: var(--space-3);
    box-sizing: border-box;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  .message {
    position: absolute;
    inset: auto var(--space-1) var(--space-1);
    margin: 0;
    padding: var(--space-1) var(--space-2);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    color: var(--color-text);
    box-shadow: var(--shadow-2);
    font-size: var(--font-size-s);
  }
  .message.error {
    color: var(--color-problem);
  }
  .message span {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
