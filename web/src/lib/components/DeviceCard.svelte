<script lang="ts">
  import type { Device } from '$lib/devices';
  import { iconPath } from '$lib/icons';
  import CapabilityControl from './controls/CapabilityControl.svelte';
  import Icon from './Icon.svelte';

  /** A device with a control per capability (device list). */
  let { device }: { device: Device } = $props();
</script>

<article class="card">
  <h3>
    <Icon path={iconPath(null, device.capabilities[0]?.display_type)} />
    {device.name}
  </h3>
  {#each device.capabilities as cap (cap.id)}
    <section class="capability" aria-label={cap.name || device.name}>
      {#if device.capabilities.length > 1}
        <p class="capname"><Icon path={iconPath(null, cap.display_type)} size="1.1em" />{cap.name}</p>
      {/if}
      <CapabilityControl {cap} isGroup={device.is_group} />
    </section>
  {/each}
</article>

<style>
  /* The tile look of the dashboard: raised surface, large radius, soft shadow. */
  .card {
    background: var(--color-surface-raised);
    border: 0;
    border-radius: var(--radius-l);
    box-shadow: var(--shadow-1);
    padding: var(--space-3);
  }
  h3 {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    margin: 0 0 var(--space-2);
    font-size: var(--font-size-m);
  }
  .capability + .capability {
    border-top: 1px solid var(--color-border);
    margin-top: var(--space-3);
    padding-top: var(--space-3);
  }
  .capname {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    margin: 0 0 var(--space-1);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
</style>
