<script lang="ts">
  import { mdiCalendar } from '@mdi/js';
  import { addDays } from '$lib/recur';
  import { clockFormatter, clockOf, eventTitle, isRunning, nextToday } from '$lib/calendar/format';
  import { configIds, createCalendarFeed, now } from '$lib/calendar/store.svelte';
  import type { WidgetProps } from '../contract';
  import ChipBody from './ChipBody.svelte';
  import { labelPosition } from '../display';

  /**
   * `info_calendar` (Nächster Termin): the next event of today that is
   * still to come or running ("14:00 Zahnarzt", "jetzt …"), else an all-day
   * one ("Heute Urlaub"), else "Heute frei", over calendar_ids (none: all
   * the viewer sees). Private events read "Privater Termin": the core masks
   * them per viewer and calendar, the chip never sees their titles.
   */
  let { config, host }: WidgetProps = $props();

  const ids = $derived(configIds(config));
  const feed = $derived(createCalendarFeed((today) => ({ from: today, to: addDays(today, 1) }), ids));
  const data = $derived($feed.status === 'ready' ? $feed.data : null);
  const next = $derived(data ? nextToday(data.events, data.today, $now) : null);
  const formatClock = $derived(clockFormatter(host.locale));

  const pair = $derived.by(() => {
    if (!data) return { value: '–', label: host.t('calendar.chip.next') };
    if (!next) return { value: host.t('calendar.chip.free'), label: host.t('calendar.chip.next') };
    const when = next.all_day ? host.t('calendar.chip.today') : isRunning(next, $now) ? host.t('calendar.now') : formatClock(clockOf(next.start));
    return { value: when, label: eventTitle(next, host.t) };
  });
</script>

<ChipBody labelPosition={labelPosition(config)} icon={mdiCalendar} pairs={[pair]} />
