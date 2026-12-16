<script lang="ts">
  import type { CapabilityState } from '$lib/devices';
  import { appIcons } from '$lib/icons';
  import { planLightsOff, runLightsOff } from '$lib/lights-off';
  import type { BoundCapability } from '$lib/widgets/contract';
  import Icon from '../Icon.svelte';

  /**
   * "Aus" / "Alle aus": switches off the lights of `bound` that are on and
   * that the viewer may control (see planLightsOff). Always shown, so the
   * layout does not jump; disabled while there is nothing to switch off,
   * busy (spinner) while the commands go out. The result is announced by
   * the notice of the page (LightsOffNotice).
   */
  let {
    bound,
    stateOf,
    send,
    label,
    ariaLabel,
    variant = 'section',
    disabled = false
  }: {
    bound: BoundCapability[];
    stateOf: (capId: string) => CapabilityState | undefined;
    send: (capId: string, name: string) => Promise<void>;
    label: string;
    ariaLabel: string;
    variant?: 'section' | 'chip';
    /** Nothing may be switched now (the dashboard is being edited). */
    disabled?: boolean;
  } = $props();

  let busy = $state(false);
  const plan = $derived(planLightsOff(bound, stateOf));
  const idle = $derived(plan.send.length === 0 && plan.gated === 0);

  async function press() {
    if (busy || disabled || idle) return;
    busy = true;
    try {
      await runLightsOff(plan, send);
    } finally {
      busy = false;
    }
  }
</script>

<button
  type="button"
  class="lights-off {variant}"
  aria-label={ariaLabel}
  aria-busy={busy}
  disabled={disabled || idle || busy}
  onclick={press}
>
  {#if busy}
    <span class="spinner" aria-hidden="true"></span>
  {:else}
    <Icon path={appIcons.lightsOff} size="1.25em" />
  {/if}
  <span class="text">{label}</span>
</button>

<style>
  .lights-off {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    box-sizing: border-box;
    min-height: 2.75rem;
    min-width: 2.75rem;
    padding: 0 var(--space-3);
    color: var(--color-text);
    font: inherit;
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: normal;
    text-transform: none;
    white-space: nowrap;
    cursor: pointer;
  }
  .section {
    flex: none;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
  }
  .chip {
    border: 0;
    border-radius: inherit;
    background: none;
    font-size: inherit;
    font-weight: normal;
  }
  .lights-off:hover:not(:disabled) {
    background: var(--color-accent-soft);
  }
  .lights-off:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .lights-off:disabled {
    cursor: default;
    opacity: 0.55;
  }
  .lights-off[aria-busy='true']:disabled {
    opacity: 1;
  }
  .spinner {
    box-sizing: border-box;
    width: 1.1rem;
    height: 1.1rem;
    border: 2px solid var(--color-border);
    border-top-color: var(--color-accent);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .spinner {
      animation-duration: 2.4s;
    }
  }
</style>
