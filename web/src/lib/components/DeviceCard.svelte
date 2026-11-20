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
  h3 {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin: 0 0 0.5rem;
    font-size: 1rem;
  }
  .capability + .capability {
    border-top: 1px solid var(--border);
    margin-top: 0.6rem;
    padding-top: 0.6rem;
  }
  .capname {
    display: flex;
    align-items: center;
    gap: 0.35rem;
    margin: 0 0 0.35rem;
    font-size: 0.9rem;
    color: var(--muted);
  }
</style>
