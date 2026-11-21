<script lang="ts">
  import type { Capability, Device } from '$lib/devices';
  import { currentState } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { unavailableReason } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';
  import CapabilityControl from '../controls/CapabilityControl.svelte';
  import Dialog from '../Dialog.svelte';

  /**
   * All functions of one capability in an overlay above the dashboard (no
   * page navigation): the full control with confirmation, PIN and pending,
   * and why it is unavailable. Escape or the close button close it; focus
   * stays inside while it is open.
   */
  let {
    cap,
    device,
    readOnly = false,
    onclose
  }: { cap: Capability; device: Device; readOnly?: boolean; onclose: () => void } = $props();

  const title = $derived(device.capabilities.length > 1 && cap.name ? `${device.name} · ${cap.name}` : device.name);
  const current = $derived(currentState(cap, $states.get(cap.id)));
  const reason = $derived(current.availability === 'unavailable' ? unavailableReason(current, t) : '');
</script>

<Dialog {title} oncancel={onclose} wide closable>
  {#if device.area}<p class="meta area">{device.area.name}</p>{/if}
  {#if reason}<p class="reason" role="status">{t('tile.unavailable')}: {reason}</p>{/if}
  <CapabilityControl {cap} {readOnly} isGroup={device.is_group} />
</Dialog>

<style>
  .area {
    margin: calc(-1 * var(--space-2)) 0 var(--space-3);
  }
  .reason {
    margin: 0 0 var(--space-3);
    color: var(--color-warn);
    font-weight: 600;
  }
</style>
