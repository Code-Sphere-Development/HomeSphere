<script lang="ts">
  import { getContext } from 'svelte';
  import type { Capability, Device } from '$lib/devices';
  import { currentState, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { unavailableReason } from '$lib/widgets/builtin/describe';
  import { goto } from '$app/navigation';
  import { session } from '$lib/stores/session';
  import { DETAIL_HISTORY_CONTEXT, type DetailHistoryLookup } from '$lib/widgets/detail-history';
  import { states } from '$lib/ws';
  import CapabilityControl from '../controls/CapabilityControl.svelte';
  import Dialog from '../Dialog.svelte';
  import { displayName } from '$lib/text';

  /**
   * All functions of one capability in an overlay above the dashboard (no
   * page navigation): the full control with confirmation, PIN and pending,
   * and why it is unavailable. Escape or the close button close it; focus
   * stays inside while it is open. On a phone it is a sheet from the bottom.
   * A numeric sensor shows its last 24 hours unless the dashboard page says
   * (by the widget option detail_history) that the widget showing it does not.
   */
  let {
    cap,
    device,
    readOnly = false,
    widgetConfig,
    onclose
  }: { cap: Capability; device: Device; readOnly?: boolean; widgetConfig?: Record<string, unknown>; onclose: () => void } = $props();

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
  const historyLookup = getContext<DetailHistoryLookup | undefined>(DETAIL_HISTORY_CONTEXT);
  const history = $derived(historyLookup?.(cap.id) ?? true);
  // What a thermostat is doing right now ("heizt gerade"), when the plugin reports it.
  const action = $derived.by(() => {
    if (cap.type !== 'climate') return '';
    const a = str(current.reported, 'action');
    const key = a ? `controls.action_${a}` : '';
    return key && t(key) !== key ? t(key) : '';
  });
  const subtitle = $derived([device.area?.name, action].filter(Boolean).join(' · '));
  const reason = $derived(current.availability === 'unavailable' ? unavailableReason(current, t) : '');
</script>

{#snippet titleContent()}
  <a class="device-link" {href} title={linkLabel} aria-label={linkLabel} onclick={open}>{devName}</a>{suffix}
{/snippet}

<Dialog {title} titleContent={isAdmin ? titleContent : undefined} oncancel={onclose} wide closable sheet>
  {#if subtitle}<p class="meta area">{subtitle}</p>{/if}
  {#if reason}<p class="reason" role="status">{t('tile.unavailable')}: {reason}</p>{/if}
  <CapabilityControl
    {cap}
    {readOnly}
    isGroup={device.is_group}
    detail
    {history}
    deviceName={device.name}
    siblings={device.capabilities}
    {widgetConfig}
  />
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
