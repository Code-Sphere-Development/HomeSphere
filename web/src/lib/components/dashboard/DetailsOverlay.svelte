<script lang="ts">
  import type { Capability, Device } from '$lib/devices';
  import { currentState } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { unavailableReason } from '$lib/widgets/builtin/describe';
  import { goto } from '$app/navigation';
  import { session } from '$lib/stores/session';
  import { states } from '$lib/ws';
  import CapabilityControl from '../controls/CapabilityControl.svelte';
  import Dialog from '../Dialog.svelte';
  import { displayName } from '$lib/text';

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

  const devName = $derived(displayName(device.name));
  const title = $derived(device.capabilities.length > 1 && cap.name ? `${devName} · ${cap.name}` : devName);
  const isAdmin = $derived(!!$session.state?.user?.is_admin);
  // The device page also serves groups (/admin/devices/{id} loads them like devices).
  const href = $derived(`/admin/devices/${encodeURIComponent(device.id)}`);
  const linkLabel = $derived(t('tile.open_device', { name: devName }));
  const suffix = $derived(title.slice(devName.length));

  // Close the dialog first, then navigate (plain clicks only).
  function open(e: MouseEvent) {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    // Read the target before closing: onclose() clears the parent's reference,
    // after which the props (and thus href) can no longer be read.
    const target = href;
    onclose();
    void goto(target);
  }
  const current = $derived(currentState(cap, $states.get(cap.id)));
  const reason = $derived(current.availability === 'unavailable' ? unavailableReason(current, t) : '');
</script>

{#snippet titleContent()}
  <a class="device-link" {href} title={linkLabel} aria-label={linkLabel} onclick={open}>{devName}</a>{suffix}
{/snippet}

<Dialog {title} titleContent={isAdmin ? titleContent : undefined} oncancel={onclose} wide closable>
  {#if device.area}<p class="meta area">{device.area.name}</p>{/if}
  {#if reason}<p class="reason" role="status">{t('tile.unavailable')}: {reason}</p>{/if}
  <CapabilityControl {cap} {readOnly} isGroup={device.is_group} />
</Dialog>

<style>
  .device-link {
    color: var(--color-accent);
    text-decoration: none;
    border-radius: 0.25rem;
  }
  .device-link:hover,
  .device-link:focus-visible {
    text-decoration: underline;
  }
  .device-link:focus-visible {
    outline: 2px solid var(--color-accent);
    outline-offset: 2px;
  }
  .area {
    margin: calc(-1 * var(--space-2)) 0 var(--space-3);
  }
  .reason {
    margin: 0 0 var(--space-3);
    color: var(--color-warn);
    font-weight: 600;
  }
</style>
