<script lang="ts">
  import { onMount } from 'svelte';
  import { formatEnergy, formatPower, powerCapabilities, powerRows, type EnergyRange } from '$lib/energy';
  import { flowGroups, flowLayout, type FlowEntry } from '$lib/energy-flow';
  import { formatShare } from '$lib/energy-model';
  import { createCapabilityWatcher } from '$lib/live';
  import { displayName } from '$lib/text';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { energyFor, energySource } from '../energy-source';
  import { stripRoom } from '../room-name';

  type Mode = 'now' | EnergyRange;
  const ALL_MODES: Mode[] = ['now', 'day', 'week', 'month'];
  /** Below this width the diagram becomes one block per room (no horizontal scrolling on a phone). */
  const WIDE = 560;

  /**
   * `energy_flow` ("Energieverteilung"): where the measured energy goes, as a
   * flow diagram: the sum on the left, the rooms in the middle, the devices
   * on the right; a band is as wide as its share. "Jetzt" shows the power
   * (W, with a gentle motion in the bands unless the user prefers reduced
   * motion), the other periods the consumption (kWh). Small devices fold into
   * "Sonstige" per room, devices without a room stand under "Ohne Raum".
   * Choosing a room (its chip or its bar) dims the others. Narrow: one block
   * per room. A table below the diagram is the accessible view. There is no
   * main meter in the data yet, so the left side is the sum of the devices.
   */
  let { host }: WidgetProps = $props();

  let mode = $state<Mode>('week');
  let chosen = false;
  let focus = $state<string | null>(null);
  let boxW = $state(0);

  const watcher = createCapabilityWatcher();
  const hasPower = $derived(powerCapabilities($energySource.devices).length > 0);
  // Without power sensors there is no "Jetzt".
  const MODES = $derived(ALL_MODES.filter((m) => m !== 'now' || hasPower));
  const ids = $derived(mode === 'now' ? powerCapabilities($energySource.devices).map((p) => p.cap.id) : []);
  $effect(() => watcher.set(ids));
  onMount(() => () => watcher.stop());

  // Only the chosen period is requested (the stores are shared with the other widgets).
  let periodData = $state<import('$lib/energy').EnergyData | null>(null);
  let failed = $state(false);
  $effect(() => {
    if (mode === 'now') {
      periodData = null;
      return;
    }
    periodData = null;
    failed = false;
    return energyFor(mode).subscribe((s) => {
      periodData = s.status === 'ready' ? s.data : null;
      failed = s.status === 'failed';
    });
  });

  // Power sensors but no energy counters: the periods are empty, so start with "Jetzt" (until the user chooses).
  $effect(() => {
    if (!chosen && mode !== 'now' && hasPower && periodData && periodData.meters === 0) mode = 'now';
  });

  const areaOf = $derived(new Map($energySource.devices.map((d) => [d.id, d.area])));
  const fmt = (v: number) => (mode === 'now' ? formatPower(v) : formatEnergy(v));
  const entries = $derived.by((): FlowEntry[] => {
    const rows =
      mode === 'now'
        ? powerRows($energySource.devices, (id) => $states.get(id)).map((r) => ({ id: r.deviceId, name: r.name, value: r.watts }))
        : (periodData?.devices ?? []).map((d) => ({ id: d.device_id, name: displayName(d.name), value: d.kwh }));
    return rows.map((r) => {
      const a = areaOf.get(r.id) ?? null;
      return { ...r, name: stripRoom(r.name, a?.name), roomId: a?.id ?? null, roomName: a?.name ?? '' };
    });
  });
  const groups = $derived(
    flowGroups(entries, {
      otherLabel: host.t('widgets.energy.other'),
      noRoomLabel: host.t('widgets.energy.flow_no_room'),
      unmeasuredLabel: host.t('widgets.energy.flow_unmeasured')
    })
  );
  const total = $derived(groups.reduce((a, g) => a + g.value, 0));
  const devices = $derived(groups.reduce((a, g) => a + g.items.reduce((b, i) => b + (i.count ?? 1), 0), 0));
  const wide = $derived(boxW >= WIDE);
  const layout = $derived(wide && groups.length > 0 ? flowLayout(groups, { width: boxW, sourceName: host.t('widgets.energy.flow_measured'), padRight: boxW < 640 ? 150 : boxW < 900 ? 190 : 230 }) : null);
  const modeName = (m: Mode) => host.t(m === 'now' ? 'widgets.energy.flow_now' : `widgets.energy.ranges.${m}`);
  const summary = $derived(host.t('widgets.energy.flow_summary', { range: modeName(mode), total: fmt(total), rooms: groups.filter((g) => !g.noRoom).length, devices }));
  const ready = $derived(mode === 'now' ? $energySource.loaded : periodData !== null);
  const maxItem = $derived(Math.max(0, ...groups.flatMap((g) => g.items.map((i) => i.value))));
  const dim = (gid: string) => focus !== null && focus !== gid;
  const clip = (s: string, chars: number) => (s.length > chars ? `${s.slice(0, Math.max(1, chars - 1))}…` : s);
  const toggle = (gid: string) => (focus = focus === gid ? null : gid);
  const pad = $derived(layout ? layout.width - layout.cols.item - layout.cols.bar - 8 : 0);
</script>

<div class="flow" role="group" aria-label={host.t('widgets.energy.flow_title')}>
  <div class="head">
    <strong>{host.t('widgets.energy.flow_title')}</strong>
    <div class="seg" role="group" aria-label={host.t('widgets.energy.range')}>
      {#each MODES as m (m)}
        <button type="button" class:secondary={mode !== m} aria-pressed={mode === m} onclick={() => ((mode = m), (chosen = true), (focus = null))}>{modeName(m)}</button>
      {/each}
    </div>
  </div>

  <div class="stage" bind:clientWidth={boxW}>
    {#if groups.length > 0 && ready}
      {#if layout}
        <svg class:live={mode === 'now'} viewBox={`0 0 ${layout.width} ${layout.height}`} width={layout.width} height={layout.height} role="img" aria-label={summary}>
          {#each layout.links as l (l.id)}
            <g class:dim={dim(l.groupId)}>
              <path d={l.d} fill={l.color} class="band" />
              {#if mode === 'now'}<path d={l.mid} class="run" />{/if}
            </g>
          {/each}
          {#each layout.nodes as n (n.id)}
            <g class:dim={n.kind !== 'source' && dim(n.groupId)}>
              {#if n.kind === 'source'}
                <rect x={n.x} y={n.y} width={n.w} height={Math.max(2, n.h)} rx="4" fill="var(--color-text)" />
                <text x={n.x - 8} y={n.y + n.h / 2 - 2} text-anchor="end" class="strong">{n.name}</text>
                <text x={n.x - 8} y={n.y + n.h / 2 + 13} text-anchor="end" class="muted">{fmt(n.value)}</text>
              {:else if n.kind === 'room'}
                <rect x={n.x} y={n.y} width={n.w} height={Math.max(2, n.h)} rx="4" fill={n.color} />
                <text x={n.x + n.w / 2} y={n.y - 5} text-anchor="middle" class="strong">{clip(n.name, 22)} <tspan class="muted">{fmt(n.value)}</tspan><title>{n.name}</title></text>
              {:else}
                <rect x={n.x} y={n.y} width={n.w} height={Math.max(2, n.h)} rx="3" fill={n.color} />
                <text x={n.x + n.w + 8} y={n.slotY + n.slotH / 2 + 4}>{clip(n.name, Math.floor(pad / 6.2) - fmt(n.value).length - 2)} <tspan class="muted">{fmt(n.value)}</tspan><title>{n.name}: {fmt(n.value)}</title></text>
              {/if}
            </g>
          {/each}
        </svg>
      {:else}
        <div class="blocks">
          <p class="sumrow"><strong>{host.t('widgets.energy.flow_measured')}</strong><span>{fmt(total)}</span></p>
          <div class="split" aria-hidden="true">
            {#each groups as g (g.id)}<i style:width="{(g.value / total) * 100}%" style:background={g.color} class:dim={dim(g.id)}></i>{/each}
          </div>
          {#each groups as g (g.id)}
            <section class="room" class:dim={dim(g.id)}>
              <button type="button" class="rh" aria-pressed={focus === g.id} onclick={() => toggle(g.id)}>
                <i class="dot" style:background={g.color} aria-hidden="true"></i>
                <span class="rn">{g.name}</span>
                <span class="rv">{fmt(g.value)} · {formatShare(g.value / total)}</span>
              </button>
              <ul>
                {#each g.items as it (it.id)}
                  <li>
                    <span class="in" title={it.name}>{it.name}{#if it.other}{' '}<span class="muted">({host.t('widgets.energy.flow_others', { count: it.count ?? 0 })})</span>{/if}</span>
                    <span class="iv">{fmt(it.value)}</span>
                    <span class="ib" aria-hidden="true"><span style:width="{(it.value / maxItem) * 100}%" style:background={g.color}></span></span>
                  </li>
                {/each}
              </ul>
            </section>
          {/each}
        </div>
      {/if}
      {#if layout}
      <div class="chips" role="group" aria-label={host.t('widgets.energy.flow_rooms')}>
        {#each groups as g (g.id)}
          <button type="button" class="chip" class:on={focus === g.id} aria-pressed={focus === g.id} onclick={() => toggle(g.id)}>
            <i class="dot" style:background={g.color} aria-hidden="true"></i>{g.name}
          </button>
        {/each}
      </div>
      {/if}
      <p class="meta">{host.t('widgets.energy.flow_note')}</p>
      <table class="sr-only">
        <caption>{summary}</caption>
        <thead>
          <tr>
            <th scope="col">{host.t('widgets.energy.flow_rooms')}</th>
            <th scope="col">{host.t('widgets.energy.device')}</th>
            <th scope="col">{host.t('widgets.energy.consumption')}</th>
            <th scope="col">{host.t('widgets.energy.flow_share')}</th>
          </tr>
        </thead>
        <tbody>
          {#each groups as g (g.id)}
            {#each g.items as it (it.id)}
              <tr>
                <th scope="row">{g.name}</th>
                <td>{it.name}</td>
                <td>{fmt(it.value)}</td>
                <td>{formatShare(it.value / total)}</td>
              </tr>
            {/each}
          {/each}
        </tbody>
      </table>
    {:else if failed}
      <p class="meta" role="status">{host.t('widgets.energy.failed')}</p>
    {:else if !ready}
      <p class="meta" role="status">{host.t('widgets.graph.loading')}</p>
    {:else}
      <p class="meta" role="status">{mode === 'now' ? host.t('widgets.energy.power_empty') : host.t('widgets.energy.flow_empty')}</p>
    {/if}
  </div>
</div>

<style>
  .flow {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: var(--space-2);
  }
  .head strong {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .seg {
    flex: 1 1 17rem;
    max-width: 22rem;
    margin-left: auto;
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    overflow: hidden;
  }
  .seg button {
    min-width: 0;
    padding-inline: var(--space-1);
    border: 0;
    border-radius: 0;
    box-shadow: none;
    white-space: nowrap;
    font-size: var(--font-size-s, 0.9rem);
  }
  .seg button + button {
    border-left: 1px solid var(--color-border);
  }
  .seg button:focus-visible {
    outline-offset: -3px;
  }
  .stage {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    min-width: 0;
  }
  svg {
    display: block;
    max-width: 100%;
    height: auto;
  }
  text {
    fill: var(--color-text);
    font-size: 12px;
  }
  text.strong {
    font-weight: 700;
  }
  .muted {
    fill: var(--color-text-muted);
    color: var(--color-text-muted);
    font-weight: 400;
  }
  .band {
    opacity: 0.3;
  }
  .run {
    fill: none;
    stroke: var(--color-surface-raised);
    stroke-width: 2;
    stroke-linecap: round;
    stroke-dasharray: 3 13;
    opacity: 0.8;
  }
  .live .run {
    animation: run 1.8s linear infinite;
  }
  @keyframes run {
    to {
      stroke-dashoffset: -16;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .live .run {
      animation: none;
    }
  }
  g,
  .room,
  .split i {
    transition: opacity 0.15s;
  }
  .dim {
    opacity: 0.14;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .chip {
    min-height: 2.75rem;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0 var(--space-3);
    border: 1px solid var(--color-border);
    border-radius: 99px;
    background: var(--color-surface-raised);
    color: var(--color-text);
    box-shadow: none;
    font-size: var(--font-size-s);
  }
  .chip.on {
    background: var(--color-accent-soft);
    border-color: var(--color-accent);
  }
  .dot {
    display: inline-block;
    flex: none;
    width: 0.7rem;
    height: 0.7rem;
    border-radius: 3px;
  }
  .meta {
    margin: 0;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  /* Narrow: one block per room. */
  .blocks {
    display: grid;
    gap: var(--space-3);
  }
  .sumrow {
    display: flex;
    justify-content: space-between;
    margin: 0;
  }
  .split {
    display: flex;
    height: 0.9rem;
    gap: 2px;
    border-radius: 0.5rem;
    overflow: hidden;
  }
  .split i {
    display: block;
    min-width: 2px;
  }
  .rh {
    width: 100%;
    min-height: 2.75rem;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0 var(--space-1);
    background: none;
    border: 0;
    box-shadow: none;
    color: var(--color-text);
    font: inherit;
    text-align: left;
  }
  .rh[aria-pressed='true'] {
    background: var(--color-accent-soft);
    border-radius: var(--radius-m);
  }
  .rn {
    flex: 1;
    min-width: 0;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rv {
    font-variant-numeric: tabular-nums;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    white-space: nowrap;
  }
  .room ul {
    list-style: none;
    margin: 0;
    padding: 0 0 0 var(--space-4);
    display: grid;
    gap: var(--space-2);
  }
  .room li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 2px var(--space-3);
  }
  .in {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .iv {
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .ib {
    grid-column: 1 / -1;
    height: 0.4rem;
    border-radius: 0.5rem;
    background: var(--color-surface-sunken);
    overflow: hidden;
  }
  .ib span {
    display: block;
    height: 100%;
    border-radius: 0.5rem;
  }
  @container tile (max-height: 11rem) {
    .seg {
      display: none;
    }
  }
</style>
