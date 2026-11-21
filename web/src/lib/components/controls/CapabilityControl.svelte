<script lang="ts">
  import type { Component } from 'svelte';
  import { ApiError } from '$lib/api';
  import { currentState, sendCommand, type Capability } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import { states } from '$lib/ws';
  import Icon from '../Icon.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import PinDialog from './PinDialog.svelte';
  import type { ControlProps } from './types';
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
  import VacuumControl from './VacuumControl.svelte';

  /**
   * One capability with its state and the control of its technical type
   * (the commands are those of the type; the display type only changes
   * icon and wording). Handles the command flow: confirmation for security
   * relevant capabilities, PIN, errors, "wird geschaltet…" and skipped
   * group members.
   */
  let { cap, readOnly = false, isGroup = false }: { cap: Capability; readOnly?: boolean; isGroup?: boolean } =
    $props();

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
    event: EventControl,
    generic: GenericControl
  };

  type Req = { name: string; args: Record<string, unknown>; confirm: boolean };

  const live = $derived($states.get(cap.id));
  const current = $derived(currentState(cap, live));
  const locked = $derived(readOnly || cap.level !== 'control');
  const unavailable = $derived(current.availability === 'unavailable');
  let busy = $state(false);
  let localPending = $state(false);
  let confirmReq = $state<Req | null>(null);
  let pinReq = $state<Req | null>(null);
  let pinError = $state('');
  let error = $state('');
  let notice = $state('');

  const disabled = $derived(locked || unavailable || busy);
  const pending = $derived(current.pending || localPending);
  const Control = $derived(isGroup ? SwitchControl : (controls[cap.type] ?? GenericControl));
  // Only what the server offers is ever shown or sent.
  const commands = $derived(cap.commands ?? []);

  // A new state (from the API or the WebSocket) replaces the local guess.
  $effect(() => {
    void live;
    void cap.state;
    localPending = false;
  });

  function run(name: string, args: Record<string, unknown> = {}, confirmed = false) {
    if (disabled || !commands.includes(name)) return;
    error = '';
    notice = '';
    const req: Req = { name, args, confirm: cap.security_relevant && confirmed };
    if (cap.security_relevant && !confirmed) {
      confirmReq = req;
      return;
    }
    if (cap.require_pin) {
      pinError = '';
      pinReq = req;
      return;
    }
    void send(req);
  }

  async function send(req: Req, pin?: string) {
    busy = true;
    // A state that arrives while the request runs (WebSocket or a reload)
    // is newer than the answer: then the local guess must not be set.
    const liveBefore = live;
    const stateBefore = cap.state;
    try {
      const res = await sendCommand(cap.id, req.name, req.args, { confirm: req.confirm, pin });
      pinReq = null;
      localPending = res.pending && live === liveBefore && cap.state === stateBefore;
      const n = res.skipped.length;
      if (n > 0) notice = t(n === 1 ? 'controls.skipped_one' : 'controls.skipped', { count: n });
    } catch (e) {
      const code = e instanceof ApiError ? e.code : '';
      if (code === 'confirmation_required') {
        // The core treats it as security relevant: ask, then send again.
        pinReq = null;
        confirmReq = { ...req, confirm: false };
      } else if (code === 'pin_invalid') {
        pinError = t('controls.pin_invalid');
        pinReq = req;
      } else {
        pinReq = null;
        error = errorMessage(e);
      }
    } finally {
      busy = false;
    }
  }

  function onConfirmed() {
    const r = confirmReq;
    confirmReq = null;
    if (!r) return;
    const req = { ...r, confirm: true };
    if (cap.require_pin) {
      pinError = '';
      pinReq = req;
    } else void send(req);
  }

  function onPin(pin: string) {
    if (pinReq) void send(pinReq, pin);
  }
</script>

<div class="cap" data-type={cap.type}>
  <div class="status" aria-live="polite">
    {#if unavailable}
      <span class="badge warn" data-status="unavailable">
        <Icon path={appIcons.unavailable} size="1.1em" />{t('controls.unavailable')}
      </span>
    {:else if current.availability !== 'available'}
      <span class="badge" data-status="unknown"><Icon path={appIcons.unknown} size="1.1em" />{t('controls.unknown')}</span>
    {/if}
    {#if pending && !unavailable}
      <span class="badge" data-status="pending"><Icon path={appIcons.pending} size="1.1em" />{t('controls.pending')}</span>
    {:else if current.unconfirmed}
      <span class="badge warn" data-status="unconfirmed">
        <Icon path={appIcons.unavailable} size="1.1em" />{t('controls.unconfirmed')}
      </span>
    {/if}
    {#if locked && commands.length > 0}
      <span class="badge" data-status="read-only"><Icon path={appIcons.readOnly} size="1.1em" />{t('controls.read_only')}</span>
    {/if}
  </div>

  <Control {cap} {current} {disabled} {isGroup} {commands} {run} />

  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}
    <p class="toast" role="status">
      {notice}
      <button type="button" class="link" onclick={() => (notice = '')}>{t('common.close')}</button>
    </p>
  {/if}
</div>

{#if confirmReq}
  <ConfirmDialog
    message={t('controls.confirm_message', { name: cap.name, command: t(`commands.${confirmReq.name}`) })}
    onconfirm={onConfirmed}
    oncancel={() => (confirmReq = null)}
  />
{/if}
{#if pinReq}
  <PinDialog error={pinError} {busy} onsubmit={onPin} oncancel={() => (pinReq = null)} />
{/if}

<style>
  .cap {
    display: grid;
    gap: 0.5rem;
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
    border: 1px solid var(--border);
    color: var(--muted);
  }
  .badge.warn {
    color: var(--warn);
    border-color: currentColor;
    font-weight: 600;
  }
  .toast {
    margin: 0;
    padding: 0.5rem 0.75rem;
    border-radius: 0.5rem;
    background: var(--notice-bg);
    font-size: 0.9rem;
  }
</style>
