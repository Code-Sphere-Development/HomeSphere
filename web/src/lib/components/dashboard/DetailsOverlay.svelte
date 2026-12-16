<script lang="ts">
  import { getContext } from 'svelte';
  import type { Capability, Device } from '$lib/devices';
  import { bool, currentState, str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { vacuumPrimary } from '$lib/vacuum';
  import { unavailableReason } from '$lib/widgets/builtin/describe';
  import { goto } from '$app/navigation';
  import { session } from '$lib/stores/session';
  import { DETAIL_HISTORY_CONTEXT, type DetailHistoryLookup } from '$lib/widgets/detail-history';
  import { states } from '$lib/ws';
  import CapabilityControl from '../controls/CapabilityControl.svelte';
  import { CommandFlow } from '../controls/command-flow.svelte';
  import OnOffSwitch from '../controls/OnOffSwitch.svelte';
  import Icon from '../Icon.svelte';
  import { mdiPause, mdiPlay } from '@mdi/js';
  import Dialog from '../Dialog.svelte';
  import { displayName } from '$lib/text';

  /**
   * All functions of one capability in an overlay above the dashboard (no
   * page navigation): the full control with confirmation, PIN and pending,
   * and why it is unavailable. Escape or the close button close it; focus
   * stays inside while it is open. On a phone it is a sheet from the bottom.
   * A numeric sensor shows its last 24 hours unless the dashboard page says
   * (by the widget option detail_history) that the widget showing it does not.
   * A media player has its on/off switch in the header, next to the close
   * button (it shares the command flow with the control below); the room line
   * is left out when the title already names the room.
   * A robot vacuum has its main key (start, pause, resume) there in the same place, with the same flow.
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
  const isMedia = $derived(cap.type === 'media_player');
  const isVacuum = $derived(cap.type === 'vacuum');
  const roomInTitle = $derived((isMedia || isVacuum) && !!device.area && title.toLowerCase().includes(device.area.name.toLowerCase()));
  const subtitle = $derived([roomInTitle ? '' : device.area?.name, action].filter(Boolean).join(' · '));
  const locked = $derived(readOnly || cap.level !== 'control');
  const unavailable = $derived(current.availability === 'unavailable');
  // The media player's and the vacuum's flow is made here, so the header's key and the control share confirmation, PIN and errors.
  const flow = new CommandFlow(
    () => cap,
    () => $states.get(cap.id),
    () => locked || unavailable
  );
  const commands = $derived(cap.commands ?? []);
  const canPower = $derived(isMedia && commands.includes('turn_on') && commands.includes('turn_off') && !locked);
  const primary = $derived(isVacuum && !locked ? vacuumPrimary(commands, str(current.reported, 'state')) : null);
  const reason = $derived(current.availability === 'unavailable' ? unavailableReason(current, t) : '');
</script>

{#snippet titleContent()}
  <a class="device-link" {href} title={linkLabel} aria-label={linkLabel} onclick={open}>{devName}</a>{suffix}
{/snippet}

{#snippet powerSwitch()}
  <OnOffSwitch
    compact
    on={bool(current.reported, 'on')}
    disabled={unavailable || flow.busy}
    label={t('controls.power')}
    onchange={(v) => flow.run(v ? 'turn_on' : 'turn_off')}
  />
{/snippet}

{#snippet primaryKey()}
  {#if primary}
    <button
      type="button"
      class="primary-key"
      data-testid="vacuum-primary"
      data-command={primary.command}
      disabled={unavailable || flow.busy}
      onclick={() => flow.run(primary.command)}
    >
      <Icon path={primary.command === 'pause' ? mdiPause : mdiPlay} size="1.3rem" />
      <span>{t(`controls.vacuum_${primary.label}`)}</span>
    </button>
  {/if}
{/snippet}

<Dialog {title} titleContent={isAdmin ? titleContent : undefined} headActions={canPower ? powerSwitch : primary ? primaryKey : undefined} focusBox={isVacuum} oncancel={onclose} wide closable sheet>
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
    flow={isMedia || isVacuum ? flow : undefined}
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
  /* The switch in the header gets a full touch target. */
  :global(.head-actions .switch.compact) {
    min-width: 2.75rem;
    min-height: 2.75rem;
    justify-content: center;
    margin-block: -0.5rem;
  }
  /* The robot's main key in the header: a full touch target, the accent colour of a primary action. */
  .primary-key {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    min-height: 2.75rem;
    min-width: 2.75rem;
    padding: 0 var(--space-3);
    border: 0;
    border-radius: var(--radius-m);
    background: var(--color-accent);
    color: var(--color-accent-text);
    font: inherit;
    font-weight: 700;
    white-space: nowrap;
    margin-block: -0.4rem;
  }
  .primary-key:disabled {
    opacity: 0.5;
  }
  .primary-key:focus-visible {
    outline: 3px solid var(--color-focus);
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
