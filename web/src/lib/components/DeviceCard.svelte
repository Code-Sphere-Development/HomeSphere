<script lang="ts">
  import type { Device } from '$lib/devices';
  import { iconPath } from '$lib/icons';
  import CapabilityControl from './controls/CapabilityControl.svelte';
  import Icon from './Icon.svelte';
  import { displayName } from '$lib/text';

  /** A device with a control per capability (device list). */
  let { device }: { device: Device } = $props();
</script>

<article class="card">
  <h3>
    <Icon path={iconPath(null, device.capabilities[0]?.display_type)} />
    {displayName(device.name)}
  </h3>
  {#each device.capabilities as cap (cap.id)}
    <section class="capability" aria-label={cap.name || displayName(device.name)}>
      {#if device.capabilities.length > 1}
        <p class="capname"><Icon path={iconPath(null, cap.display_type)} size="1.1em" />{cap.name}</p>
      {/if}
      <CapabilityControl {cap} isGroup={device.is_group} />
    </section>
  {/each}
</article>

<style>
  /* The tile look of the dashboard: raised surface, large radius, contour and soft shadow. */
  .card {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    min-width: 0;
    background: var(--color-surface-raised);
    border: 0;
    border-radius: var(--radius-l);
    box-shadow: var(--shadow-1);
    padding: var(--space-3) var(--space-4) var(--space-4);
  }
  h3 {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    margin: 0;
    min-height: 2rem;
    font-size: 0.875rem;
    font-weight: 600;
  }
  h3 :global(svg) {
    flex: none;
    color: var(--color-text-muted);
  }
  .capability {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
  }
  .capability + .capability {
    border-top: 1px solid var(--color-border-subtle);
    padding-top: var(--space-3);
  }
  .capname {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    margin: 0;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .capability :global(.field) {
    gap: 2px;
  }
</style>
