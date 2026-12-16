<script lang="ts">
  import { mdiAlertCircle, mdiBattery, mdiBatteryAlert, mdiBatteryCharging, mdiBatteryOutline, mdiHomeImportOutline, mdiMagnify, mdiPause, mdiPlay, mdiRobotVacuum, mdiStop } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import { bool, str, type Capability, type CapabilityState } from '$lib/devices';
  import type { Translate } from '$lib/desk';
  import { formatNumber } from '$lib/i18n';
  import { errorText, selectOptions, sensorNumber, vacuumPhase, vacuumPrimary, vacuumRooms, type VacuumSetup } from '$lib/vacuum';
  import { valueLabel, vacuumStateText } from '$lib/widgets/builtin/describe';
  import Icon from '../Icon.svelte';

  /**
   * The operation of a robot vacuum, one component for the details dialog, the large `vacuum` card and the
   * widget: the state in words with the battery, the running cleaning (time, area), the error; large keys
   * for start / pause / resume (the main key), stop, back to the station and "find me"; the suction, water
   * and mode choices as segments (or a list when there are many or long options); the rooms to clean (when
   * the robot reports rooms) and, below, everything else the device offers. Only what the device offers
   * shows; a choice that is locked right now is disabled. `send` runs a command of one of the robot's
   * capabilities (its own command path: confirmation, PIN). `showPrimary` off: the main key stands elsewhere
   * (the dialog's header). `more` is the dialog's list of the other functions; `onmore` the card's key that
   * opens it.
   */
  let {
    setup,
    stateOf,
    t,
    readOnly = false,
    send,
    showPrimary = true,
    spread = false,
    more,
    onmore
  }: {
    setup: VacuumSetup;
    stateOf: (capId: string) => CapabilityState | undefined;
    t: Translate;
    readOnly?: boolean;
    send: (capId: string, name: string, args?: Record<string, unknown>) => Promise<unknown>;
    showPrimary?: boolean;
    /** The rest of a tall frame goes between the blocks (the large card), not as a hole at the bottom. */
    spread?: boolean;
    more?: Snippet;
    onmore?: () => void;
  } = $props();

  const vac = $derived(setup.vacuum);
  const vs = $derived(stateOf(vac.id));
  const unavailable = $derived(vs?.availability === 'unavailable');
  const raw = $derived(vs ? str(vs.reported, 'state') : undefined);
  const phase = $derived(vacuumPhase(raw));
  const may = (cap: Capability | undefined, cmd: string) =>
    !!cap && !readOnly && cap.level === 'control' && (cap.commands ?? []).includes(cmd) && stateOf(cap.id)?.availability !== 'unavailable';

  const cap1 = (s: string) => (s ? s.charAt(0).toUpperCase() + s.slice(1) : s);
  const statusText = $derived(unavailable ? cap1(t('controls.unavailable')) : raw ? cap1(vacuumStateText(vac, raw, t)) : '–');

  // Battery.
  const level = $derived(setup.battery ? sensorNumber(stateOf(setup.battery.id)) : undefined);
  const charging = $derived((setup.charging ? bool(stateOf(setup.charging.id)?.reported, 'on') : undefined) === true || raw === 'charging');
  const batteryIcon = $derived(charging ? mdiBatteryCharging : level === undefined ? mdiBatteryOutline : level <= 15 ? mdiBatteryAlert : level >= 90 ? mdiBattery : mdiBatteryOutline);
  const batteryText = $derived(level === undefined ? '' : `${formatNumber(Math.round(level))} %`);

  // The running cleaning.
  const minutes = $derived(setup.time ? sensorNumber(stateOf(setup.time.id)) : undefined);
  const area = $derived(setup.area ? sensorNumber(stateOf(setup.area.id)) : undefined);
  const hasRun = $derived(!!setup.time || !!setup.area);
  const runText = $derived(
    [
      minutes !== undefined ? t('controls.vacuum_min', { value: formatNumber(Math.round(minutes)) }) : '',
      area !== undefined ? t('controls.vacuum_area', { value: formatNumber(area, { maximumFractionDigits: 1 }) }) : ''
    ]
      .filter(Boolean)
      .join(' · ')
  );

  // The error: in the large card a line is reserved whenever the robot has an error capability (the card keeps its height).
  const problem = $derived.by(() => {
    const text = errorText(setup.error, setup.error ? stateOf(setup.error.id) : undefined);
    return text || (phase === 'error' ? t('controls.vacuum_error') : '');
  });
  const showProblem = $derived((spread && !!setup.error) || !!problem);

  // The keys.
  const primary = $derived(showPrimary ? vacuumPrimary(vac.commands ?? [], raw) : null);
  const primaryOk = $derived(primary ? may(vac, primary.command) && !unavailable : false);
  const keys = $derived(
    [
      { id: 'stop', icon: mdiStop, label: t('controls.vacuum_stop'), name: t('commands.stop'), run: () => void send(vac.id, 'stop'), ok: may(vac, 'stop') && !unavailable, show: (vac.commands ?? []).includes('stop') },
      { id: 'dock', icon: mdiHomeImportOutline, label: t('controls.vacuum_dock'), name: t('commands.return_home'), run: () => void send(vac.id, 'return_home'), ok: may(vac, 'return_home') && !unavailable, show: (vac.commands ?? []).includes('return_home') },
      {
        id: 'locate',
        icon: mdiMagnify,
        label: t('controls.vacuum_locate'),
        name: setup.locate ? setup.locate.name : t('controls.vacuum_locate'),
        run: () => setup.locate && void send(setup.locate.id, 'press'),
        ok: may(setup.locate, 'press'),
        show: !!setup.locate
      }
    ].filter((k) => k.show)
  );
  const columns = $derived(keys.length + (primary ? 2 : 0));
  const primaryIcon = $derived(primary?.command === 'pause' ? mdiPause : mdiPlay);

  // Choices.
  const modes = $derived(
    setup.modes.map((cap) => {
      const options = selectOptions(cap);
      const current = str(stateOf(cap.id)?.reported, 'option');
      const text = (o: string) => valueLabel(cap, o) ?? o;
      const segmented = options.length >= 2 && options.length <= 4 && options.reduce((n, o) => n + text(o).length, 0) <= 30;
      return { cap, options, current, text, segmented, ok: may(cap, 'select_option') };
    })
  );

  // Rooms.
  const rooms = $derived(vacuumRooms(vac));
  const canRooms = $derived(rooms.length > 0 && (vac.commands ?? []).includes('clean_rooms'));
  let picked = $state<string[]>([]);
  const selected = $derived(rooms.filter((r) => picked.includes(r.id)).map((r) => r.id));
  const roomsOk = $derived(may(vac, 'clean_rooms') && !unavailable);
  const toggleRoom = (id: string) => (picked = picked.includes(id) ? picked.filter((x) => x !== id) : [...picked, id]);
  async function cleanRooms() {
    if (selected.length === 0) return;
    const res = await send(vac.id, 'clean_rooms', { rooms: selected.join(',') });
    if (res === 'sent' || res === undefined) picked = [];
  }
  const hasMore = $derived(setup.rest.length > 0 || setup.wear.length > 0);
</script>

<div class="vac" class:spread data-testid="vacuum-panel" data-phase={phase} role="group" aria-label={vac.name || t('display_types.vacuum')}>
  <div class="status" aria-live="polite">
    <span class="sym" aria-hidden="true"><Icon path={mdiRobotVacuum} size="1.9rem" /></span>
    <div class="st">
      <strong class="state" data-testid="vacuum-state">{statusText}</strong>
      {#if setup.battery || charging}
        <span class="meta line" data-testid="vacuum-battery">
          <Icon path={batteryIcon} size="1.15rem" label={t('controls.vacuum_battery')} />
          {#if batteryText}{batteryText}{:else}–{/if}{#if charging && raw !== 'charging'}&nbsp;· {t('controls.vacuum_charging')}{/if}
        </span>
      {/if}
    </div>
  </div>

  {#if hasRun}
    <p class="meta run" data-testid="vacuum-run"><span class="label">{t('controls.vacuum_clean')}</span> {runText || '–'}</p>
  {/if}
  {#if showProblem}
    <p class="problem" class:idle={!problem} role={problem ? 'alert' : undefined} data-testid="vacuum-error">
      {#if problem}<Icon path={mdiAlertCircle} size="1.15rem" />{problem}{:else}&nbsp;{/if}
    </p>
  {/if}

  {#if primary || keys.length > 0}
    <div class="keys" style:--cols={columns} role="group" aria-label={t('controls.vacuum_actions')}>
      {#if primary}
        <button type="button" class="key main" data-key="primary" data-command={primary.command} disabled={!primaryOk} onclick={() => void send(vac.id, primary.command)}>
          <Icon path={primaryIcon} size="1.6rem" />
          <span>{t(`controls.vacuum_${primary.label}`)}</span>
        </button>
      {/if}
      {#each keys as k (k.id)}
        <button type="button" class="key" data-key={k.id} disabled={!k.ok} aria-label={k.name} onclick={k.run}>
          <Icon path={k.icon} size="1.4rem" />
          <span>{k.label}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#each modes as m (m.cap.id)}
    <div class="mode" data-mode={m.cap.key}>
      <span class="meta label" id={`vm-${m.cap.id}`}>{m.cap.name}</span>
      {#if m.segmented}
        <div class="seg" role="radiogroup" aria-labelledby={`vm-${m.cap.id}`}>
          {#each m.options as o (o)}
            <button
              type="button"
              role="radio"
              aria-checked={m.current === o}
              class:on={m.current === o}
              disabled={!m.ok}
              onclick={() => void send(m.cap.id, 'select_option', { option: o })}>{m.text(o)}</button>
          {/each}
        </div>
      {:else}
        <select
          aria-labelledby={`vm-${m.cap.id}`}
          value={m.current ?? ''}
          disabled={!m.ok}
          onchange={(e) => e.currentTarget.value && void send(m.cap.id, 'select_option', { option: e.currentTarget.value })}
        >
          {#if !m.current || !m.options.includes(m.current)}<option value="" disabled>–</option>{/if}
          {#each m.options as o (o)}<option value={o}>{m.text(o)}</option>{/each}
        </select>
      {/if}
    </div>
  {/each}

  {#if canRooms}
    <div class="rooms" data-testid="vacuum-rooms">
      <span class="meta label" id="vacuum-rooms-label">{t('controls.vacuum_rooms')}</span>
      <div class="chips" role="group" aria-labelledby="vacuum-rooms-label">
        {#each rooms as r (r.id)}
          <button type="button" class="chip" aria-pressed={selected.includes(r.id)} class:on={selected.includes(r.id)} disabled={!roomsOk} title={r.name} onclick={() => toggleRoom(r.id)}>{r.name}</button>
        {/each}
      </div>
      <button type="button" class="key wide" data-key="clean_rooms" disabled={!roomsOk || selected.length === 0} onclick={() => void cleanRooms()}>
        <span>{selected.length > 0 ? t('controls.vacuum_clean_rooms_n', { count: selected.length }) : t('commands.clean_rooms')}</span>
      </button>
    </div>
  {/if}

  {#if onmore && hasMore}
    <button type="button" class="secondary more" data-testid="vacuum-more" onclick={onmore}>{t('controls.vacuum_more')}</button>
  {/if}
  {#if more}{@render more()}{/if}
</div>

<style>
  .vac {
    display: grid;
    gap: var(--space-3);
    min-width: 0;
    align-content: start;
  }
  .vac.spread {
    height: 100%;
    align-content: space-between;
    gap: var(--space-1);
  }
  .status {
    display: flex;
    gap: var(--space-3);
    align-items: center;
    min-width: 0;
  }
  .sym {
    display: inline-grid;
    place-items: center;
    flex: none;
    width: 3.25rem;
    height: 3.25rem;
    border-radius: 50%;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  [data-phase='cleaning'] .sym {
    background: var(--color-accent);
    border-color: var(--color-accent);
    color: var(--color-accent-text);
  }
  [data-phase='error'] .sym {
    border-color: var(--color-warn);
    color: var(--color-warn);
  }
  .st {
    display: grid;
    gap: 0.1rem;
    min-width: 0;
  }
  .state {
    font-size: 1.2rem;
    overflow-wrap: anywhere;
  }
  .line {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
  }
  .meta {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  .run {
    margin: 0;
  }
  .label {
    text-transform: uppercase;
    letter-spacing: 0.07em;
    font-weight: 600;
  }
  .problem {
    display: flex;
    align-items: center;
    gap: 0.3rem;
    margin: 0;
    min-height: 1.4rem;
    color: var(--color-warn);
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .keys {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    gap: var(--space-2);
  }
  button {
    font: inherit;
  }
  button:focus-visible,
  select:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .key {
    display: inline-flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.15rem;
    min-width: 2.75rem;
    min-height: 3.5rem;
    padding: 0.2rem var(--space-2);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface);
    color: var(--color-text);
    font-size: var(--font-size-s);
    line-height: 1.15;
    text-align: center;
  }
  .key span {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .key.main {
    grid-column: span 2;
    flex-direction: row;
    gap: var(--space-2);
    background: var(--color-accent);
    border-color: var(--color-accent);
    color: var(--color-accent-text);
    font-size: 1rem;
    font-weight: 700;
  }
  .key.wide {
    flex-direction: row;
    min-height: 2.75rem;
    width: 100%;
  }
  .key:disabled,
  .seg button:disabled,
  .chip:disabled {
    opacity: 0.5;
  }
  .mode,
  .rooms {
    display: grid;
    gap: var(--space-1);
  }
  .seg {
    display: flex;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    overflow: hidden;
    background: var(--color-surface);
  }
  .seg button {
    flex: 1 1 0;
    min-width: 0;
    min-height: 2.75rem;
    padding: 0 var(--space-2);
    border: 0;
    border-left: 1px solid var(--color-border);
    border-radius: 0;
    background: none;
    color: var(--color-text);
    font-size: var(--font-size-s);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .seg button:first-child {
    border-left: 0;
  }
  .seg button.on {
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 700;
  }
  .mode select {
    min-height: 2.75rem;
  }
  .chips {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--space-2);
  }
  .chip {
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface);
    color: var(--color-text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chip.on {
    background: var(--color-accent);
    border-color: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 700;
  }
  .more {
    min-height: 2.75rem;
  }
</style>
