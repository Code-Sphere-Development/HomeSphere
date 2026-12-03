<script lang="ts">
  import { mdiLightbulb, mdiLightbulbOff } from '@mdi/js';
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { bool, num, str, type Capability } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import type { BoundCapability, WidgetProps } from '../contract';
  import { isReadOnly, valueLabel } from './describe';

  /**
   * `printer`: a 3D printer card bound to one device (made for the Bambu Lab
   * plugin, works for any device with the same capability keys): model and
   * status chip, progress ring with remaining time and layer, nozzle/bed/
   * chamber temperatures, current file, and the controls light, pause,
   * resume, stop (asks first) and speed. Whatever the device does not have
   * is left out; an offline printer says so and cannot be controlled.
   */
  let { bound, config, host, readOnly }: WidgetProps = $props();

  const find = (key: string): BoundCapability | undefined => bound.find((b) => b.cap.key === key);
  const stateOf = (key: string) => {
    const b = find(key);
    return b ? host.state(b.cap.id) : undefined;
  };
  const val = (key: string) => num(stateOf(key)?.reported, 'value');
  const known = (key: string) => {
    const s = stateOf(key);
    return !!s && s.availability !== 'unavailable' && s.availability !== 'unknown';
  };
  const can = (key: string, cmd: string) => {
    const b = find(key);
    return !!b && !isReadOnly(readOnly, b.cap) && (b.cap.commands ?? []).includes(cmd);
  };

  const device = $derived(bound[0]?.device);
  const name = $derived(typeof config.name === 'string' && config.name.trim() ? config.name.trim() : (device?.name ?? ''));
  const online = $derived.by(() => {
    const o = bool(stateOf('online')?.reported, 'on');
    if (o !== undefined) return o;
    const any = bound.map((b) => host.state(b.cap.id)).filter((s) => s !== undefined);
    return !(any.length > 0 && any.every((s) => s.availability === 'unavailable'));
  });
  const stateCap = $derived(find('state')?.cap);
  const status = $derived(str(stateOf('state')?.reported, 'value'));
  const statusText = $derived(!online ? host.t('widgets.printer.offline') : status ? (stateCap && valueLabel(stateCap, status)) || status : host.t('state.unknown'));
  const tone = $derived(!online ? 'off' : status === 'failed' || bool(stateOf('has_error')?.reported, 'on') ? 'error' : status === 'running' || status === 'prepare' ? 'ok' : status === 'pause' ? 'warn' : 'idle');
  const errorText = $derived.by(() => {
    const c = find('error')?.cap;
    const v = str(stateOf('error')?.reported, 'value');
    if (!c || !v || v === 'none') return bool(stateOf('has_error')?.reported, 'on') ? host.t('widgets.printer.error') : '';
    return valueLabel(c, v) ?? v;
  });

  const progress = $derived(known('progress') ? Math.max(0, Math.min(100, val('progress') ?? 0)) : undefined);
  const remaining = $derived(known('remaining') ? val('remaining') : undefined);
  const layer = $derived(known('layer') ? val('layer') : undefined);
  const totalLayers = $derived(known('total_layers') ? val('total_layers') : undefined);
  const file = $derived(known('file') ? str(stateOf('file')?.reported, 'value') : undefined);
  const active = $derived(status === 'running' || status === 'pause' || status === 'prepare');

  /** "1 h 20 min" / "45 min" from minutes. */
  function duration(min: number): string {
    const m = Math.round(min);
    return m >= 60 ? host.t('widgets.printer.hm', { h: Math.floor(m / 60), m: m % 60 }) : host.t('widgets.printer.min', { m });
  }
  const temps = $derived(
    [
      ['nozzle', 'nozzle_target'],
      ['bed', 'bed_target'],
      ['chamber', '']
    ]
      .filter(([k]) => known(k))
      .map(([k, target]) => {
        const cur = val(k);
        const tgt = target && known(target) ? val(target) : undefined;
        const fmt = (n: number) => `${formatNumber(n, { maximumFractionDigits: 0 })} °C`;
        return { key: k, label: find(k)?.cap.name || host.t(`widgets.printer.${k}`), text: cur === undefined ? '–' : tgt ? `${fmt(cur)} / ${fmt(tgt)}` : fmt(cur) };
      })
  );

  const lightOn = $derived(bool(stateOf('light')?.reported, 'on'));
  const lightCap = $derived(find('light')?.cap);
  const speedCap = $derived<Capability | undefined>(find('speed')?.cap);
  const speed = $derived(str(stateOf('speed')?.reported, 'option'));
  const speedOptions = $derived.by(() => {
    const o = speedCap?.attributes.options;
    return Array.isArray(o) ? o.filter((v): v is string => typeof v === 'string') : [];
  });
  const buttons = $derived(
    ['pause', 'resume', 'stop'].filter((k) => can(k, 'press') && (k !== 'resume' || status === 'pause' || status === undefined) && (k !== 'pause' || status !== 'pause') && (k === 'resume' || status === undefined || active))
  );

  const send = (key: string, cmd: string, args?: Record<string, unknown>) => {
    const b = find(key);
    if (b) void host.command(b.cap.id, cmd, args).catch(() => {});
  };
  let confirmStop = $state(false);
  const R = 34;
  const C = 2 * Math.PI * R;
</script>

{#if bound.length > 0}
  <div class="printer" data-testid="printer">
    <header>
      <div class="title">
        <strong>{name}</strong>
        {#if device?.model}<span class="meta">{device.model}</span>{/if}
      </div>
      <span class="chip {tone}" data-testid="status">{statusText}</span>
    </header>

    {#if !online}
      <p class="meta" role="status">{host.t('widgets.printer.offline_hint')}</p>
    {/if}

    {#if progress !== undefined}
      <div class="job">
        <svg viewBox="0 0 80 80" class="ring" role="img" aria-label={`${host.t('widgets.printer.progress')}: ${Math.round(progress)} %`}>
          <circle cx="40" cy="40" r={R} class="track" />
          <circle cx="40" cy="40" r={R} class="bar" stroke-dasharray={C} stroke-dashoffset={C * (1 - progress / 100)} transform="rotate(-90 40 40)" />
          <text x="40" y="45" text-anchor="middle">{Math.round(progress)} %</text>
        </svg>
        <div class="facts">
          {#if remaining !== undefined && active}<span data-testid="remaining">{host.t('widgets.printer.remaining', { time: duration(remaining) })}</span>{/if}
          {#if layer !== undefined}
            <span class="meta" data-testid="layer">
              {totalLayers ? host.t('widgets.printer.layer_of', { layer, total: totalLayers }) : host.t('widgets.printer.layer', { layer })}
            </span>
          {/if}
          {#if file}<span class="meta file" title={file}>{file}</span>{/if}
        </div>
      </div>
    {:else if file}
      <span class="meta file" title={file}>{file}</span>
    {/if}

    {#if errorText && online}<p class="error" role="alert">{errorText}</p>{/if}

    {#if temps.length > 0}
      <dl class="temps">
        {#each temps as t (t.key)}
          <div><dt class="meta">{t.label}</dt><dd>{t.text}</dd></div>
        {/each}
      </dl>
    {/if}

    {#if online && (lightCap || buttons.length > 0 || speedOptions.length > 0)}
      <div class="controls">
        {#if lightCap && can('light', 'turn_on') && can('light', 'turn_off')}
          <button type="button" class="secondary" aria-pressed={lightOn === true} onclick={() => send('light', lightOn ? 'turn_off' : 'turn_on')}>
            <Icon path={lightOn ? mdiLightbulb : mdiLightbulbOff} size="1.2rem" />
            {host.t('widgets.printer.light')}
          </button>
        {/if}
        {#each buttons as k (k)}
          <button type="button" class="secondary" data-action={k} onclick={() => (k === 'stop' ? (confirmStop = true) : send(k, 'press'))}>
            {host.t(`widgets.printer.${k}`)}
          </button>
        {/each}
        {#if speedOptions.length > 0 && can('speed', 'select_option')}
          <label class="speed">
            <span class="meta">{host.t('widgets.printer.speed')}</span>
            <select value={speed ?? ''} onchange={(e) => e.currentTarget.value && send('speed', 'select_option', { option: e.currentTarget.value })}>
              {#if !speed}<option value="" disabled>–</option>{/if}
              {#each speedOptions as o (o)}<option value={o}>{(speedCap && valueLabel(speedCap, o)) || o}</option>{/each}
            </select>
          </label>
        {/if}
      </div>
    {/if}
  </div>

  {#if confirmStop}
    <Dialog title={host.t('widgets.printer.stop_title')} oncancel={() => (confirmStop = false)}>
      <p>{host.t('widgets.printer.stop_message', { name })}</p>
      {#snippet footer()}
        <button type="button" class="secondary" onclick={() => (confirmStop = false)}>{host.t('common.cancel')}</button>
        <button
          type="button"
          data-testid="confirm-stop"
          onclick={() => {
            confirmStop = false;
            send('stop', 'press');
          }}
        >
          {host.t('widgets.printer.stop')}
        </button>
      {/snippet}
    </Dialog>
  {/if}
{/if}

<style>
  .printer {
    height: 100%;
    overflow: auto;
    padding: var(--space-3);
    display: grid;
    align-content: start;
    gap: var(--space-2);
  }
  header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: var(--space-2);
  }
  .title {
    display: grid;
    min-width: 0;
  }
  .chip {
    flex: none;
    padding: 0.1rem 0.6rem;
    border-radius: 999px;
    font-size: var(--font-size-s);
    background: var(--color-surface-sunken);
  }
  .chip.ok {
    background: color-mix(in srgb, var(--color-ok) 20%, transparent);
    color: var(--color-ok);
  }
  .chip.warn {
    background: color-mix(in srgb, var(--color-warn) 20%, transparent);
    color: var(--color-warn);
  }
  .chip.error {
    background: color-mix(in srgb, var(--color-problem) 20%, transparent);
    color: var(--color-problem);
  }
  .job {
    display: flex;
    gap: var(--space-3);
    align-items: center;
  }
  .ring {
    width: 5rem;
    height: 5rem;
    flex: none;
  }
  .track,
  .bar {
    fill: none;
    stroke-width: 7;
  }
  .track {
    stroke: var(--color-surface-sunken);
  }
  .bar {
    stroke: var(--color-accent);
    stroke-linecap: round;
  }
  .ring text {
    fill: currentColor;
    font-size: 16px;
    font-weight: 600;
  }
  .facts {
    display: grid;
    gap: 0.15rem;
    min-width: 0;
  }
  .file {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .error {
    margin: 0;
    color: var(--color-problem);
  }
  .temps {
    margin: 0;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }
  .temps dd {
    margin: 0;
  }
  .controls {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: end;
  }
  .controls button {
    min-height: 2.5rem;
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
  }
  .speed {
    display: grid;
    gap: 0.1rem;
  }
</style>
