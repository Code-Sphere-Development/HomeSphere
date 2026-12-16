<script lang="ts">
  import type { SubWidget } from '$lib/dashboards';
  import type { Device } from '$lib/devices';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import '$lib/widgets/builtin';
  import { provideChipSiblings } from '$lib/widgets/chip-siblings';
  import { widgetRevision } from '$lib/widgets/registry';
  import { states } from '$lib/ws';
  import { chipConditionOk, conditionIds, resolveChip, type ResolvedChip } from './chips';
  import ChipFrame from './ChipFrame.svelte';
  import DetailsOverlay from './DetailsOverlay.svelte';

  /**
   * The subheader of a tab: a row of info chips in their stored order that
   * wraps on narrow screens. Everything comes from `devices` (what the
   * viewer gets): a chip bound to a capability shows only when the viewer
   * sees it; count and average chips aggregate only the viewer's own
   * capabilities. Without a chip to show it renders nothing (takes no room).
   * Live states are subscribed for exactly the capabilities the chips use,
   * and those their visibility conditions (`visible_if`) read: a chip whose
   * condition does not hold is not rendered (the row closes up; with no chip
   * left the whole row goes).
   */
  let {
    subheader,
    devices,
    formFactor = 'desktop',
    controls = true
  }: {
    subheader: SubWidget[];
    devices: Device[];
    formFactor?: FormFactor;
    /** Chips that send commands ("all off") are offered; false for a kiosk. */
    controls?: boolean;
  } = $props();

  /** The chips that can be shown at all (before their conditions). */
  const resolved = $derived.by(() => {
    void $widgetRevision;
    const out: ResolvedChip[] = [];
    for (const widget of subheader) {
      const r = resolveChip(widget, devices);
      if (!r) continue;
      // "All off" is a control: not in a kiosk, not for a viewer who may control none of the lights.
      if (widget.type === 'lights_off' && (!controls || !r.bound.some((b) => b.cap.level === 'control'))) continue;
      out.push(r);
    }
    return out;
  });
  const capsById = $derived(new Map(devices.flatMap((d) => d.capabilities.map((c) => [c.id, c] as const))));
  const condIds = $derived(conditionIds(resolved.map((c) => c.widget)));
  /** The chips to render: the conditional ones only while their condition holds. */
  const chips = $derived(resolved.filter((c) => chipConditionOk(c.widget, capsById, $states)));

  // Unnamed info_value chips per device: those of one device need their value named to be told apart.
  provideChipSiblings(
    (deviceId) =>
      chips.filter((c) => c.widget.type === 'info_value' && !(typeof c.widget.config?.name === 'string' && c.widget.config.name.trim()) && c.bound[0]?.device.id === deviceId).length
  );

  // The shown chips' capabilities and those the conditions read (a hidden chip's own values are not needed until it shows).
  const ids = $derived([...new Set([...chips.flatMap((c) => c.bound.map((b) => b.cap.id)), ...condIds])]);
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(ids));
  $effect(() => () => watcher.stop());

  let details = $state<{ capId: string; readOnly: boolean } | null>(null);
  const detailsRef = $derived.by(() => {
    if (!details) return undefined;
    for (const c of chips) {
      const b = c.bound.find((x) => x.cap.id === details!.capId);
      if (b) return b;
    }
    return undefined;
  });
</script>

{#if chips.length > 0}
  <ul class="subheader" aria-label={t('dashboard.subheader')}>
    {#each chips as c (c.widget.id)}
      <ChipFrame
        widget={c.widget}
        entry={c.entry}
        bound={c.bound}
        {formFactor}
        onDetails={(capId, readOnly) => (details = { capId, readOnly })}
      />
    {/each}
  </ul>
{/if}

{#if details && detailsRef}
  <DetailsOverlay cap={detailsRef.cap} device={detailsRef.device} readOnly={details.readOnly} onclose={() => (details = null)} />
{/if}

<style>
  .subheader {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin: 0 0 var(--space-4);
    padding: 0;
    list-style: none;
  }
</style>
