<script lang="ts">
  import { untrack } from 'svelte';
  import { locale, t } from '$lib/i18n';
  import { FREQS, invalidField, isDate, MAX_INTERVAL, normalizeRule, upcoming, WEEKDAYS, weekdayOffset, type Freq, type Mode, type Rule, type Weekday } from '$lib/recur';
  import { describeRule, monthName } from '$lib/recur/describe';

  /**
   * The recurrence of a task: off, or frequency, interval, mode and the
   * weekdays / day of month / date of a fixed plan. Below, the rule as a
   * sentence ("Jede Woche Mo und Do") and its next three dates, computed
   * with the port of the core's rules (the same as the core will use).
   * onchange gets the rule as the core expects it (null: no recurrence)
   * and whether it is complete.
   */
  let {
    value,
    due,
    onchange
  }: {
    value: Rule | null;
    /** The first due date (YYYY-MM-DD, "" none): anchor of the plan and of the preview. */
    due: string;
    onchange: (rule: Rule | null, valid: boolean) => void;
  } = $props();

  const uid = `rule-${Math.random().toString(36).slice(2)}`;

  // The draft keeps fields of other frequencies while switching back and forth.
  // svelte-ignore state_referenced_locally
  const start = value;
  // svelte-ignore state_referenced_locally
  const anchor = isDate(due) ? due : '';
  let enabled = $state(start !== null);
  let freq = $state<Freq>(start?.freq ?? 'weekly');
  let interval = $state<number>(start?.interval ?? 1);
  let mode = $state<Mode>(start?.mode ?? 'fixed');
  let weekdays = $state<Weekday[]>(start?.weekdays ?? (anchor ? [WEEKDAYS[weekdayOffset(anchor)]] : []));
  let monthday = $state<number>(start?.monthday ?? (anchor ? Number(anchor.slice(8, 10)) : 1));
  let month = $state<number>(start?.month ?? (anchor ? Number(anchor.slice(5, 7)) : 1));

  // A due date set or changed later sets, unless chosen by hand or
  // stored, the weekday of a weekly plan and day and month of a monthly or
  // yearly plan.
  let weekdayChosen = (start?.weekdays?.length ?? 0) > 0;
  let dayChosen = start?.monthday !== undefined;
  $effect(() => {
    const d = due;
    if (!isDate(d)) return;
    untrack(() => {
      if (!weekdayChosen || weekdays.length === 0) weekdays = [WEEKDAYS[weekdayOffset(d)]];
      if (!dayChosen) {
        monthday = Number(d.slice(8, 10));
        month = Number(d.slice(5, 7));
      }
    });
  });

  const rule = $derived<Rule>(normalizeRule({ freq, interval: Number(interval), mode, weekdays, monthday: Number(monthday), month: Number(month) }));
  const invalid = $derived(enabled ? invalidField(rule) : '');

  $effect(() => {
    const r = enabled ? rule : null;
    const ok = invalid === '';
    untrack(() => onchange(r, ok));
  });

  function toggleDay(w: Weekday, on: boolean) {
    weekdayChosen = true;
    weekdays = on ? [...weekdays.filter((x) => x !== w), w] : weekdays.filter((x) => x !== w);
  }

  const dayFormat = $derived(new Intl.DateTimeFormat($locale, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' }));
  const formatDay = (d: string) => dayFormat.format(new Date(`${d}T00:00:00Z`));
  const preview = $derived(enabled && invalid === '' && isDate(due) ? upcoming(rule, due, 3) : []);
</script>

<fieldset class="rule">
  <legend>{t('tasks.rule.title')}</legend>
  <label class="inline">
    <input type="checkbox" bind:checked={enabled} />
    <span>{t('tasks.rule.repeat')}</span>
  </label>

  {#if enabled}
    <div class="row">
      <label class="field" for="{uid}-interval">
        <span>{t('tasks.rule.every')}</span>
        <input id="{uid}-interval" type="number" min="1" max={MAX_INTERVAL} step="1" bind:value={interval} aria-invalid={invalid === 'recurrence.interval' ? 'true' : undefined} />
      </label>
      <label class="field" for="{uid}-freq">
        <span>{t('tasks.rule.interval')}</span>
        <select id="{uid}-freq" value={freq} onchange={(e) => (freq = e.currentTarget.value as Freq)}>
          {#each FREQS as f (f)}<option value={f}>{t(`tasks.rule.unit.${f}`)}</option>{/each}
        </select>
      </label>
    </div>

    <div class="choice" role="radiogroup" aria-label={t('tasks.rule.mode')}>
      {#each ['fixed', 'after_done'] as const as m (m)}
        <label class="inline">
          <input type="radio" name="{uid}-mode" value={m} checked={mode === m} onchange={() => (mode = m)} />
          <span>{t(`tasks.rule.mode_${m}`)}</span>
        </label>
      {/each}
    </div>

    {#if mode === 'fixed' && freq === 'weekly'}
      <div class="choice" role="group" aria-label={t('tasks.rule.weekdays')}>
        {#each WEEKDAYS as w (w)}
          <label class="day">
            <input type="checkbox" checked={weekdays.includes(w)} onchange={(e) => toggleDay(w, e.currentTarget.checked)} />
            <span>{t(`tasks.weekday_short.${w}`)}</span>
          </label>
        {/each}
      </div>
    {:else if mode === 'fixed' && (freq === 'monthly' || freq === 'yearly')}
      <div class="row">
        <label class="field" for="{uid}-monthday">
          <span>{t('tasks.rule.monthday')}</span>
          <input id="{uid}-monthday" type="number" min="1" max="31" step="1" bind:value={monthday} oninput={() => (dayChosen = true)} aria-invalid={invalid === 'recurrence.monthday' ? 'true' : undefined} />
        </label>
        {#if freq === 'yearly'}
          <label class="field" for="{uid}-month">
            <span>{t('tasks.rule.month')}</span>
            <select id="{uid}-month" value={String(month)} onchange={(e) => {
                month = Number(e.currentTarget.value);
                dayChosen = true;
              }}>
              {#each Array.from({ length: 12 }, (_, i) => i + 1) as m (m)}<option value={String(m)}>{monthName(m, $locale)}</option>{/each}
            </select>
          </label>
        {/if}
      </div>
    {/if}

    {#if invalid}
      <p class="error" role="alert">{t(`tasks.rule.invalid.${invalid.slice('recurrence.'.length)}`)}</p>
    {:else}
      <div class="preview" aria-live="polite">
        <p class="sentence">{describeRule(rule, t, $locale)}</p>
        {#if preview.length > 0}
          <p class="meta">{t(mode === 'after_done' ? 'tasks.rule.next_dates_after_done' : 'tasks.rule.next_dates')}:</p>
          <ol>
            {#each preview as d (d)}<li>{formatDay(d)}</li>{/each}
          </ol>
        {:else}
          <p class="meta">{t('tasks.rule.needs_due')}</p>
        {/if}
      </div>
    {/if}
  {/if}
</fieldset>

<style>
  .rule {
    display: grid;
    gap: var(--space-2);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    padding: var(--space-3);
    margin: 0;
    min-width: 0;
  }
  legend {
    padding: 0 var(--space-1);
    font-weight: 600;
  }
  .row,
  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2) var(--space-3);
  }
  .field {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
  }
  .field input[type='number'] {
    width: 6rem;
  }
  .inline,
  .day {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
  }
  .day {
    min-width: 3.5rem;
  }
  .preview {
    background: var(--color-surface-sunken);
    border-radius: var(--radius-s);
    padding: var(--space-2) var(--space-3);
  }
  .preview p,
  .error {
    margin: 0;
  }
  .sentence {
    font-weight: 600;
  }
  ol {
    margin: var(--space-1) 0 0;
    padding-inline-start: var(--space-4);
  }
</style>
