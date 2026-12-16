<script lang="ts">
  import { untrack } from 'svelte';
  import { currentState, sendCommand } from '$lib/devices';
  import type { SubWidget } from '$lib/dashboards';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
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
    onDetails
  }: {
    widget: SubWidget;
    entry: RegisteredWidget;
    bound: BoundCapability[];
    formFactor: FormFactor;
    onDetails: (capId: string, readOnly: boolean) => void;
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
    if (widget.type !== 'lights_off' || !b || readOnly || b.cap.level !== 'control' || !(b.cap.commands ?? []).includes(name)) return 'refused' as const;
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
    openDetails: (id: string) => onDetails(id, readOnly)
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

<li class="chip" data-widget={widget.id} data-type={widget.type}>
  <svelte:boundary>
    <entry.component {config} {bound} size={{ w: 1, h: 1 }} {formFactor} {readOnly} {host} />
    {#snippet failed()}
      <span class="broken" title={t('dashboard.widget_error')}>–</span>
    {/snippet}
  </svelte:boundary>
</li>

<style>
  .chip {
    display: flex;
    min-width: 0;
    max-width: 100%;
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
  .broken {
    padding: var(--space-2) var(--space-3);
    color: var(--color-text-muted);
  }
</style>
