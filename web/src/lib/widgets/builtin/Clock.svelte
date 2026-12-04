<script lang="ts">
  import { formatDate } from '$lib/i18n';
  import type { WidgetProps } from '../contract';

  /** `clock`: time and date, updated every minute (at the full minute). */
  let { size }: WidgetProps = $props();

  let now = $state(new Date());

  $effect(() => {
    let timer: ReturnType<typeof setTimeout>;
    // Read the time from a local value, never from `now`: reading the state
    // inside the effect would make the effect depend on what it writes.
    const tick = () => {
      const t = new Date();
      now = t;
      timer = setTimeout(tick, 60_000 - (t.getTime() % 60_000) + 50);
    };
    tick();
    return () => clearTimeout(timer);
  });

  const time = $derived(formatDate(now, { timeStyle: 'short' }));
  const date = $derived(formatDate(now, { weekday: 'long', day: 'numeric', month: 'long' }));
</script>

<div class="clock" class:big={size.h >= 2}>
  <time datetime={now.toISOString()}>
    <span class="time">{time}</span>
    <span class="date">{date}</span>
  </time>
</div>

<style>
  .clock {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    align-items: center;
  }
  time {
    display: grid;
    gap: var(--space-1);
    min-width: 0;
  }
  .clock {
    min-width: 0;
    overflow: hidden;
  }
  .time {
    font-size: var(--font-size-xl);
    font-size: min(var(--font-size-xl), calc((100cqw - 1.5rem) / 3.3));
    font-weight: 650;
    line-height: 1;
    font-variant-numeric: tabular-nums;
    letter-spacing: -0.02em;
  }
  .big .time {
    font-size: calc(var(--font-size-xl) * 2);
    font-size: min(calc(var(--font-size-xl) * 2), calc((100cqw - 1.5rem) / 3.3), 45cqh);
  }
  .date {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
</style>
