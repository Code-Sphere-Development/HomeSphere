<script lang="ts">
  import { formatEnergy, type EnergyData } from '$lib/energy';
  import { averageOf, barLabel, costOf, formatMoney, labelIndexes, niceMax } from '$lib/energy-model';
  import { axisRoom } from './chartAxis';

  /**
   * The consumption chart of the Energie dashboard: a bar per hour, day or
   * month with the same stretch one range earlier pale beside it, the mean as
   * a dashed line and the running period highlighted. Hover, tap or the arrow
   * keys show the value, the comparison, the cost (with a price) and the three
   * biggest consumers of that bar. Drawn 1:1 in the room it gets (no scaling),
   * so the labels stay readable and the axis room follows the widest label.
   */
  let {
    data,
    price = null,
    t
  }: {
    data: EnergyData;
    price?: number | null;
    t: (key: string, params?: Record<string, string | number>) => string;
  } = $props();

  let boxW = $state(0);
  let boxH = $state(0);
  let active = $state<number | null>(null);

  const W = $derived(Math.max(160, boxW || 320));
  const H = $derived(Math.max(120, boxH || 180));
  const cur = $derived(data.total.map((p) => p.kwh));
  const prev = $derived(data.prev_total && data.prev_total.length === data.total.length ? data.prev_total.map((p) => p.kwh) : null);
  const hasPrev = $derived(prev !== null && prev.some((v) => v > 0));
  const top = $derived(niceMax(Math.max(0.001, ...cur, ...(hasPrev && prev ? prev : []))));
  const ticks = $derived([0, top / 2, top]);
  const pad = $derived({ l: axisRoom(ticks.map(formatEnergy), 40), r: 8, t: 18, b: 24 });
  const iw = $derived(W - pad.l - pad.r);
  const ih = $derived(H - pad.t - pad.b);
  const y = (v: number) => pad.t + ih - (v / top) * ih;
  const n = $derived(cur.length);
  const gw = $derived(iw / Math.max(1, n));
  const bw = $derived(hasPrev ? Math.max(2, Math.min(gw * 0.4, 30)) : Math.max(3, Math.min(gw * 0.64, 40)));
  const gx = (i: number) => pad.l + gw * (i + 0.5);
  const avg = $derived(averageOf(cur));
  const avgLabel = $derived(t('widgets.energy.chart.avg', { value: formatEnergy(avg) }));
  const prevName = $derived(t(`widgets.energy.chart.prev_${data.range === 'mtd' ? 'month' : data.range}`));
  const labelAt = $derived(new Set(labelIndexes(n, Math.max(2, Math.floor(iw / 54)))));
  const label = (i: number) => barLabel(data.range, data.period, data.total[i].start);
  const last = $derived(n - 1);

  /** A bar with rounded top corners. */
  function bar(x: number, v: number): string {
    const h = y(0) - y(v);
    if (h <= 0.5) return '';
    const r = Math.min(4, bw / 2, h);
    return `M${x},${y(0)}V${y(v) + r}Q${x},${y(v)} ${x + r},${y(v)}H${x + bw - r}Q${x + bw},${y(v)} ${x + bw},${y(v) + r}V${y(0)}Z`;
  }

  function onKey(e: KeyboardEvent) {
    if (n === 0) return;
    const at = active ?? last;
    const to = e.key === 'ArrowRight' ? Math.min(n - 1, at + 1) : e.key === 'ArrowLeft' ? Math.max(0, at - 1) : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : null;
    if (e.key === 'Escape') {
      active = null;
    } else if (to !== null) {
      e.preventDefault();
      active = to;
    }
  }

  const tip = $derived.by(() => {
    if (active === null || active >= n) return null;
    const p = data.total[active];
    return {
      title: label(active),
      value: formatEnergy(p.kwh),
      prev: hasPrev && prev ? formatEnergy(prev[active]) : null,
      cost: price !== null ? formatMoney(costOf(p.kwh, price) ?? 0) : null,
      top: (p.top ?? []).map((d) => ({ name: d.name, value: formatEnergy(d.kwh) }))
    };
  });
  // The tip stays inside the chart: left of the bar's centre in the right half.
  const tipStyle = $derived(active === null ? '' : gx(active) > W / 2 ? `right:${Math.max(0, W - gx(active) + 8)}px` : `left:${gx(active) + 8}px`);
</script>

<div class="box" bind:clientWidth={boxW} bind:clientHeight={boxH}>
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_no_noninteractive_tabindex -->
  <svg viewBox={`0 0 ${W} ${H}`} class="chart" role="group" tabindex="0" aria-label={`${t('widgets.energy.usage_title')}. ${t('widgets.energy.chart.keys')}`} onkeydown={onKey} onfocus={() => (active ??= last)} onblur={() => (active = null)}>
    {#each ticks as tk (tk)}
      <line x1={pad.l} x2={W - pad.r} y1={y(tk)} y2={y(tk)} class="grid" />
      <text x={pad.l - 6} y={y(tk)} class="axis ylab" text-anchor="end" dominant-baseline="middle">{formatEnergy(tk)}</text>
    {/each}
    {#each cur as v, i (data.total[i].start)}
      {@const x0 = hasPrev ? gx(i) - bw - 1 : gx(i) - bw / 2}
      {#if active === i}<rect x={gx(i) - gw / 2} y={pad.t} width={gw} height={ih} class="sel" />{/if}
      {#if hasPrev && prev}<path d={bar(x0, prev[i])} class="prev" />{/if}
      <path d={bar(hasPrev ? gx(i) + 1 : x0, v)} class="bar" class:now={i === last} />
    {/each}
    {#if n > 1 && avg > 0}
      <line x1={pad.l} x2={W - pad.r} y1={y(avg)} y2={y(avg)} class="avg" />
      <text x={W - pad.r} y={y(avg) - 4} class="axis" text-anchor="end">{avgLabel}</text>
    {/if}
    {#each [...labelAt] as i (i)}
      <text x={gx(i)} y={H - 7} class="axis" class:strong={i === last} text-anchor={i === 0 && gx(i) - pad.l < 22 ? 'start' : i === last && W - gx(i) < 26 ? 'end' : 'middle'}>{label(i)}</text>
    {/each}
    {#each cur as _, i (data.total[i].start)}
      <rect
        x={gx(i) - gw / 2}
        y={pad.t}
        width={gw}
        height={ih + 18}
        class="hit"
        role="presentation"
        onpointerenter={() => (active = i)}
        onpointerleave={() => (active = null)}
        onclick={() => (active = active === i ? null : i)}
      />
    {/each}
  </svg>
  {#if tip}
    <div class="tip" style={tipStyle} role="status">
      <strong>{tip.title}</strong>
      <span>{t('widgets.energy.chart.now_label', { label: t('widgets.energy.chart.legend_now'), value: tip.value })}</span>
      {#if tip.prev}<span class="mut">{t('widgets.energy.chart.compare', { prev: prevName, value: tip.prev })}</span>{/if}
      {#if tip.cost}<span>{t('widgets.energy.chart.cost', { value: tip.cost })}</span>{/if}
      {#if tip.top.length}
        <span class="mut">{t('widgets.energy.chart.top')}</span>
        <ul>{#each tip.top as d (d.name)}<li><span>{d.name}</span><span>{d.value}</span></li>{/each}</ul>
      {/if}
    </div>
  {/if}
</div>
<div class="legend" aria-hidden="true">
  <span><i class="dot cur"></i>{t('widgets.energy.chart.legend_now')}</span>
  {#if hasPrev}<span><i class="dot prv"></i>{t('widgets.energy.chart.legend_prev', { prev: prevName })}</span>{/if}
</div>
<table class="sr-only">
  <caption>{t('widgets.energy.chart.table')}</caption>
  <thead>
    <tr>
      <th scope="col">{t('widgets.energy.chart.period')}</th>
      <th scope="col">{t('widgets.energy.chart.legend_now')}</th>
      {#if hasPrev}<th scope="col">{t('widgets.energy.chart.legend_prev', { prev: prevName })}</th>{/if}
    </tr>
  </thead>
  <tbody>
    {#each cur as v, i (data.total[i].start)}
      <tr>
        <th scope="row">{label(i)}</th>
        <td>{formatEnergy(v)}</td>
        {#if hasPrev && prev}<td>{formatEnergy(prev[i])}</td>{/if}
      </tr>
    {/each}
  </tbody>
</table>

<style>
  .box {
    position: relative;
    flex: 1 1 0;
    min-height: 8rem;
    min-width: 0;
  }
  .chart {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    display: block;
    border-radius: var(--radius-m);
  }
  .chart:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  .grid {
    stroke: var(--color-border-subtle);
    stroke-width: 1;
  }
  .axis {
    fill: var(--color-text-muted);
    font-size: 11px;
  }
  .axis.strong {
    fill: var(--color-text);
    font-weight: 700;
  }
  .bar {
    fill: var(--color-accent);
  }
  .bar.now {
    stroke: var(--color-text);
    stroke-width: 2;
  }
  .prev {
    fill: var(--color-surface-sunken);
    stroke: var(--color-border);
    stroke-width: 1;
  }
  .avg {
    stroke: var(--color-text-muted);
    stroke-width: 1;
    stroke-dasharray: 4 3;
  }
  .sel {
    fill: var(--color-accent-soft);
    opacity: 0.6;
  }
  .hit {
    fill: transparent;
  }
  .tip {
    position: absolute;
    top: 0;
    z-index: 2;
    max-width: min(16rem, 70%);
    display: grid;
    gap: 2px;
    padding: var(--space-2) var(--space-3);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    box-shadow: var(--shadow-1);
    font-size: var(--font-size-s);
    pointer-events: none;
  }
  .tip .mut {
    color: var(--color-text-muted);
  }
  .tip ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .tip li {
    display: flex;
    justify-content: space-between;
    gap: var(--space-3);
  }
  .tip li span:first-child {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-3);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .dot {
    display: inline-block;
    width: 0.7rem;
    height: 0.7rem;
    margin-right: 0.35rem;
    border-radius: 3px;
    vertical-align: -1px;
  }
  .dot.cur {
    background: var(--color-accent);
  }
  .dot.prv {
    background: var(--color-surface-sunken);
    border: 1px solid var(--color-border);
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
