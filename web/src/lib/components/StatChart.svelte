<script lang="ts">
  import { consumption, type StatPeriod } from '$lib/statistics';
  import { axisRoom } from './chartAxis';

  /**
   * The statistics of one capability as a small chart: for a numeric value
   * a band from minimum to maximum with the mean as a line, for an on/off
   * value bars of the on-time. One series: no legend (the dialog names it);
   * every point has a hover text; the table below is the exact view.
   */
  let {
    rows,
    kind,
    label,
    value,
    axis = value,
    fill = false
  }: {
    rows: StatPeriod[]; // oldest first
    /** numeric: min–max band with mean; onoff: on-time bars; meter: use (max − min) bars. */
    kind: 'numeric' | 'onoff' | 'meter';
    label: (r: StatPeriod) => string;
    value: (v: number) => string;
    /** Short form for the axis (default: value). */
    axis?: (v: number) => string;
    /** Fill the parent (which needs a definite height) instead of a fixed 10:3 shape: the chart is drawn 1:1 in the room it gets. */
    fill?: boolean;
  } = $props();

  let boxW = $state(0);
  let boxH = $state(0);
  const W = $derived(fill && boxW > 0 ? Math.max(120, boxW) : 600);
  const H = $derived(fill && boxH > 0 ? Math.max(64, boxH) : 180);

  // The bar value of a period (on-time, or the use of a counter).
  const barOf = (r: StatPeriod) => (kind === 'meter' ? (consumption(r) ?? 0) : (r.on_seconds ?? 0));
  const pts = $derived(rows.filter((r) => (kind === 'onoff' ? r.on_seconds !== null : r.min !== null && r.max !== null)));
  const domain = $derived.by(() => {
    if (kind !== 'numeric') return [0, Math.max(kind === 'meter' ? 0.001 : 1, ...pts.map(barOf))];
    const lo = Math.min(...pts.map((r) => r.min as number));
    const hi = Math.max(...pts.map((r) => r.max as number));
    const span = hi - lo || Math.abs(hi) || 1;
    // Values that never go below zero keep zero as the bottom.
    return [lo >= 0 ? Math.max(0, lo - span * 0.1) : lo - span * 0.1, hi + span * 0.1];
  });
  const ticks = $derived([0, 0.5, 1].map((f) => domain[0] + (domain[1] - domain[0]) * f));
  // The room left of the plot follows the widest axis label ("1.234 kWh" needs more than "4 kWh").
  const pad = $derived({ l: axisRoom(ticks.map(axis), fill && W < 260 ? 38 : 44), r: 8, t: 8, b: fill && H < 90 ? 8 : 22 });
  const iw = $derived(W - pad.l - pad.r);
  const ih = $derived(H - pad.t - pad.b);
  const y = (v: number) => pad.t + ih - ((v - domain[0]) / (domain[1] - domain[0])) * ih;
  // Without room for labels below the plot (very flat chart) they are left out.
  const showX = $derived(!fill || H >= 90);
  const step = $derived(iw / Math.max(1, pts.length));
  const x = (i: number) => pad.l + step * (i + 0.5);

  const band = $derived.by(() => {
    if (kind !== 'numeric' || pts.length < 2) return '';
    const top = pts.map((r, i) => `${x(i)},${y(r.max as number)}`);
    const bottom = pts.map((r, i) => `${x(i)},${y(r.min as number)}`).reverse();
    return `M${top.join('L')}L${bottom.join('L')}Z`;
  });
  const meanLine = $derived(
    kind === 'numeric'
      ? pts
          .map((r, i) => (r.mean === null ? null : `${x(i)},${y(r.mean)}`))
          .filter(Boolean)
          .join(' ')
      : ''
  );
  const barW = $derived(Math.max(2, step - 2)); // 2px gap between bars
  const hover = (r: StatPeriod) =>
    kind === 'numeric'
      ? `${label(r)}: ${value(r.min as number)} – ${value(r.max as number)}${r.mean !== null ? `, Ø ${value(r.mean)}` : ''}`
      : `${label(r)}: ${value(barOf(r))}`;
  // A few x labels: first, middle, last.
  const xLabels = $derived(pts.length ? [...new Set([0, Math.floor((pts.length - 1) / 2), pts.length - 1])] : []);
</script>

{#snippet chart()}
  <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-hidden="true" class="chart" class:fill>
    {#each ticks as tk (tk)}
      <line x1={pad.l} x2={W - pad.r} y1={y(tk)} y2={y(tk)} class="grid" />
      <text x={pad.l - 6} y={y(tk)} class="axis" text-anchor="end" dominant-baseline="middle">{axis(tk)}</text>
    {/each}
    {#if kind === 'numeric'}
      {#if band}<path d={band} class="band" />{/if}
      {#if pts.length > 1}<polyline points={meanLine} class="mean" />{/if}
      {#each pts as r, i (r.start)}
        {#if r.mean !== null}<circle cx={x(i)} cy={y(r.mean)} r={pts.length > 40 ? 0 : 4} class="dot" />{/if}
      {/each}
    {:else}
      {#each pts as r, i (r.start)}
        {@const h = Math.max(0, y(0) - y(barOf(r)))}
        <path
          class="bar"
          d={`M${x(i) - barW / 2},${y(0)}v${-Math.max(0, h - Math.min(4, barW / 2, h))}q0,${-Math.min(4, barW / 2, h)} ${Math.min(4, barW / 2)},${-Math.min(4, barW / 2, h)}h${barW - 2 * Math.min(4, barW / 2)}q${Math.min(4, barW / 2)},0 ${Math.min(4, barW / 2)},${Math.min(4, barW / 2, h)}v${Math.max(0, h - Math.min(4, barW / 2, h))}z`}
        />
      {/each}
    {/if}
    {#each showX ? xLabels : [] as i (i)}
      <text x={x(i)} y={H - 6} class="axis" text-anchor={i === 0 ? 'start' : i === pts.length - 1 ? 'end' : 'middle'}>{label(pts[i])}</text>
    {/each}
    <!-- Hover targets wider than the marks. -->
    {#each pts as r, i (r.start)}
      <rect x={x(i) - step / 2} y={pad.t} width={step} height={ih} class="hit"><title>{hover(r)}</title></rect>
    {/each}
  </svg>
{/snippet}

{#if pts.length > 0}
  {#if fill}
    <div class="box" bind:clientWidth={boxW} bind:clientHeight={boxH}>{@render chart()}</div>
  {:else}
    {@render chart()}
  {/if}
{/if}

<style>
  .chart {
    width: 100%;
    height: auto;
    display: block;
    margin-bottom: var(--space-3);
  }
  .box {
    position: relative;
    flex: 1 1 0;
    min-height: 0;
    min-width: 0;
  }
  .chart.fill {
    position: absolute;
    inset: 0;
    height: 100%;
    margin: 0;
  }
  .grid {
    stroke: var(--color-border-subtle);
    stroke-width: 1;
  }
  .axis {
    fill: var(--color-text-muted);
    font-size: 11px;
  }
  .band {
    fill: var(--color-accent-soft);
  }
  .mean {
    fill: none;
    stroke: var(--color-accent);
    stroke-width: 2;
    stroke-linejoin: round;
  }
  .dot {
    fill: var(--color-accent);
    stroke: var(--color-surface);
    stroke-width: 2;
  }
  .bar {
    fill: var(--color-accent);
  }
  .hit {
    fill: transparent;
  }
  .hit:hover {
    fill: var(--color-border-subtle);
    opacity: 0.4;
  }
</style>
