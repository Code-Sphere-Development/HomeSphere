<script lang="ts">
  import type { Component } from 'svelte';
  import type { CapPart } from '$lib/admin/capParts';
  import { currentState, lightLikeGroup, type Capability } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import { states } from '$lib/ws';
  import Icon from '../Icon.svelte';
  import { CommandFlow } from './command-flow.svelte';
  import CommandDialogs from './CommandDialogs.svelte';
  import type { ControlProps } from './types';
  import Self from './CapabilityControl.svelte';
  import AlarmControl from './AlarmControl.svelte';
  import BinarySensorControl from './BinarySensorControl.svelte';
  import ButtonControl from './ButtonControl.svelte';
  import CameraControl from './CameraControl.svelte';
  import ClimateControl from './ClimateControl.svelte';
  import CoverControl from './CoverControl.svelte';
  import EventControl from './EventControl.svelte';
  import FanControl from './FanControl.svelte';
  import GenericControl from './GenericControl.svelte';
  import LightControl from './LightControl.svelte';
  import LockControl from './LockControl.svelte';
  import MediaPlayerControl from './MediaPlayerControl.svelte';
  import NumberControl from './NumberControl.svelte';
  import SelectControl from './SelectControl.svelte';
  import SensorControl from './SensorControl.svelte';
  import SwitchControl from './SwitchControl.svelte';
  import TextControl from './TextControl.svelte';
  import VacuumControl from './VacuumControl.svelte';

  /**
   * One capability with its state and the control of its technical type
   * (the commands are those of the type; the display type only changes
   * icon and wording). Handles the command flow: confirmation for security
   * relevant capabilities, PIN, errors, "wird geschaltet…" and skipped
   * group members (CommandFlow).
   */
  let {
    cap,
    readOnly = false,
    isGroup = false,
    compact = false,
    part,
    showStatus = true,
    detail = false,
    history = false,
    deviceName,
    siblings,
    widgetConfig,
    flow: given
  }: {
    cap: Capability;
    readOnly?: boolean;
    isGroup?: boolean;
    compact?: boolean;
    part?: CapPart;
    showStatus?: boolean;
    detail?: boolean;
    history?: boolean;
    deviceName?: string;
    siblings?: Capability[];
    widgetConfig?: Record<string, unknown>;
    /** The command flow to use (the details dialog shares it with the controls in its header); default: its own. */
    flow?: CommandFlow;
  } = $props();

  const controls: Record<string, Component<ControlProps>> = {
    switch: SwitchControl,
    light: LightControl,
    lock: LockControl,
    cover: CoverControl,
    climate: ClimateControl,
    fan: FanControl,
    vacuum: VacuumControl,
    alarm: AlarmControl,
    sensor: SensorControl,
    binary_sensor: BinarySensorControl,
    number: NumberControl,
    select: SelectControl,
    camera: CameraControl,
    media_player: MediaPlayerControl,
    button: ButtonControl,
    text: TextControl,
    event: EventControl,
    generic: GenericControl
  };

  const live = $derived($states.get(cap.id));
  const current = $derived(currentState(cap, live));
  const locked = $derived(readOnly || cap.level !== 'control');
  const unavailable = $derived(current.availability === 'unavailable');
  const own = new CommandFlow(
    () => cap,
    () => live,
    () => locked || unavailable
  );
  const flow = $derived(given ?? own);

  // The flat, right-aligned layout is for the simple controls (and vacuum/alarm in the main bar); a media
  // player is a stack of blocks and keeps the dashboard's grid (except as one part's row), compact only drops its repeated state text.
  const flat = $derived(compact && (cap.type !== 'media_player' || part !== undefined));
  const disabled = $derived(locked || unavailable || flow.busy);
  const pending = $derived(current.pending || flow.pending);
  // A contact group (type binary_sensor) only reports: the sensor's control, with the count.
  const Control = $derived(isGroup && cap.type !== 'binary_sensor' ? (lightLikeGroup(cap) ? LightControl : SwitchControl) : (controls[cap.type] ?? GenericControl));
  // Only what the server offers is ever shown or sent.
  const commands = $derived(cap.commands ?? []);

  function run(name: string, args: Record<string, unknown> = {}, confirmed = false) {
    // The outcome is for the controls that want to know (the thermostat dial springs back on a failure).
    return flow.run(name, args, confirmed);
  }
</script>

{#snippet sibling(c: Capability)}
  <Self cap={c} readOnly={locked} compact />
{/snippet}

<div class="cap" class:compact={flat} data-type={cap.type}>
  <!-- showStatus off (the further rows of a capability with parts): the shared state badges (unavailable, unknown,
       pending from the server, unconfirmed, read-only) stand once, in the first row; here only the local "wird
       geschaltet" of a command this row sent shows. -->
  <div class="status" aria-live="polite">
    {#if showStatus}
      {#if unavailable}
        <span class="badge warn" data-status="unavailable">
          <Icon path={appIcons.unavailable} size="1.1em" />{t('controls.unavailable')}
        </span>
      {:else if current.availability !== 'available' && cap.type !== 'button'}
        <span class="badge" data-status="unknown"><Icon path={appIcons.unknown} size="1.1em" />{t('controls.unknown')}</span>
      {/if}
    {/if}
    {#if (showStatus ? pending : flow.pending) && !unavailable}
      <span class="badge" data-status="pending"><Icon path={appIcons.pending} size="1.1em" />{t('controls.pending')}</span>
    {:else if showStatus && current.unconfirmed}
      <span class="badge warn" data-status="unconfirmed">
        <Icon path={appIcons.unavailable} size="1.1em" />{t('controls.unconfirmed')}
      </span>
    {/if}
    {#if showStatus && locked && commands.length > 0}
      <span class="badge" data-status="read-only"><Icon path={appIcons.readOnly} size="1.1em" />{t('controls.read_only')}</span>
    {/if}
  </div>

  <!-- Compact and unavailable: only the badge above ("nicht verfügbar") stands for the control; the flow's errors and dialogs below stay. -->
  {#if !(compact && unavailable && showStatus)}
    <Control {cap} {current} {disabled} {isGroup} {commands} {run} {compact} {part} {detail} {history} {deviceName} readOnly={locked} {siblings} {widgetConfig} siblingRow={cap.type === 'vacuum' && detail ? sibling : undefined} />
  {/if}

  {#if flow.error}<p class="error" role="alert">{flow.error}</p>{/if}
  {#if flow.notice}
    <p class="toast" role="status">
      {flow.notice}
      <button type="button" class="link" onclick={() => (flow.notice = '')}>{t('common.close')}</button>
    </p>
  {/if}
</div>

<CommandDialogs {flow} name={cap.name} />

<style>
  .cap {
    display: grid;
    /* One column no wider than the space: long option texts (a playlist name)
       must not widen the control beyond its card. */
    grid-template-columns: minmax(0, 1fr);
    gap: 0.5rem;
  }
  /* Compact (row on the device page): status, control and messages side by side, right aligned;
     errors and notes take a full line below. */
  .cap.compact {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 0.25rem 0.5rem;
  }
  .cap.compact .badge {
    font-size: 0.75rem;
    padding: 0 0.4rem;
  }
  .cap.compact .error,
  .cap.compact .toast {
    flex-basis: 100%;
    text-align: right;
    font-size: 0.85rem;
  }
  .status {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }
  .status:empty {
    display: none;
  }
  .badge {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    font-size: 0.8rem;
    padding: 0.1rem 0.5rem;
    border-radius: 1rem;
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  .badge.warn {
    color: var(--color-warn);
    border-color: currentColor;
    font-weight: 600;
  }
  .toast {
    margin: 0;
    padding: 0.5rem 0.75rem;
    border-radius: 0.5rem;
    background: color-mix(in srgb, var(--color-accent) 12%, var(--color-surface));
    font-size: 0.9rem;
  }
</style>
