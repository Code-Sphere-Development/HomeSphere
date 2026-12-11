<script lang="ts">
  import type { AdminCapability } from '$lib/admin/types';
  import CapabilityControl from '$lib/components/controls/CapabilityControl.svelte';
  import { bool, currentState, type Capability } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { describe } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';
  import type { Snippet } from 'svelte';
  import CapTools from './CapTools.svelte';

  /**
   * A main function of the device (vacuum, climate, light …) as a full bar
   * above the groups: the name as a small label, the value large, the full
   * control next to it and, right, the chips (children) with values from the
   * groups. The bar wraps; on a phone everything stacks.
   */
  let {
    cap,
    view,
    isGroup = false,
    onsettings,
    onstats,
    children
  }: {
    cap: AdminCapability;
    view?: Capability;
    isGroup?: boolean;
    onsettings: () => void;
    onstats?: () => void;
    children?: Snippet;
  } = $props();

  const current = $derived(view ? currentState(view, $states.get(view.id)) : undefined);
  const hasControl = $derived((view?.commands ?? []).length > 0);
  const unavailable = $derived((current?.availability ?? cap.availability) === 'unavailable');
  // The on/off toggle already says "An · 60 %", the camera has nothing to say; a vacuum and an alarm
  // leave their state to the bar (compact), everything else shows its own extras below the value.
  const toggleSays = $derived(hasControl && (isGroup || ['light', 'fan'].includes(cap.type)));
  // A media player's title stands in its now-playing block: the bar says only playing or paused.
  const playerState = $derived.by(() => {
    if (cap.type !== 'media_player' || !current || isGroup) return '';
    const playing = bool(current.reported, 'playing');
    if (bool(current.reported, 'on') !== true || playing === undefined) return '';
    const s = t(playing ? 'state.playing' : 'state.paused');
    return s.charAt(0).toUpperCase() + s.slice(1);
  });
  const value = $derived(
    playerState || (view && current && cap.type !== 'camera' && !toggleSays ? describe(view, current, t, isGroup).text : '')
  );
  const compact = $derived(['vacuum', 'alarm', 'media_player'].includes(cap.type));
</script>

<section class="cap-hero" aria-label={cap.name} data-type={cap.type}>
  <div class="main">
    <div class="label">{cap.name}</div>
    {#if value}<div class="state">{value}</div>{/if}
    {#if unavailable && !(view && hasControl)}<div class="na">{t('controls.unavailable')}</div>{/if}
  </div>
  {#if view && hasControl}
    <div class="ctl"><CapabilityControl cap={view} {isGroup} {compact} /></div>
  {/if}
  <CapTools name={cap.name} {onsettings} {onstats} reserve={false} />
  {#if children}<div class="chips">{@render children()}</div>{/if}
</section>

<style>
  .cap-hero {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3) var(--space-5);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-l);
    padding: var(--space-4);
    margin-bottom: var(--space-4);
  }
  .main {
    min-width: 0;
  }
  .label {
    color: var(--color-text-muted);
    font-size: 0.8rem;
  }
  .state {
    font-size: 1.25rem;
    font-weight: 650;
    overflow-wrap: break-word;
    hyphens: auto;
  }
  .na {
    color: var(--color-warn);
    font-size: 0.85rem;
  }
  .ctl {
    min-width: 0;
    max-width: 100%;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-left: auto;
    min-width: 0;
  }
  @media (max-width: 600px) {
    .cap-hero {
      flex-direction: column;
      align-items: stretch;
      gap: var(--space-3);
    }
    .chips {
      margin-left: 0;
    }
    .cap-hero :global(.tools) {
      align-self: flex-end;
    }
  }
</style>
