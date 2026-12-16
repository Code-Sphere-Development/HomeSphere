<script lang="ts">
  import { t } from '$lib/i18n';
  import { issueMessage, joinDuration, splitDuration, type DurationUnit, type Issue } from '$lib/automations';

  /**
   * A duration in seconds, entered as an amount and a unit (the largest unit
   * that divides it evenly is shown). parts: hours, minutes and seconds as
   * three fields at once instead (a timer of 1 h 30 min 15 s).
   */
  let {
    seconds = $bindable(0),
    label,
    units = ['seconds', 'minutes', 'hours', 'days'],
    issues = [],
    hint = '',
    parts = false
  }: { seconds?: number; label: string; units?: DurationUnit[]; issues?: Issue[]; hint?: string; parts?: boolean } = $props();

  // The unit sticks while the amount changes (an amount of 0 would otherwise reset it).
  // svelte-ignore state_referenced_locally
  let unit = $state<DurationUnit>(splitDuration(seconds).unit);
  const amount = $derived(seconds === 0 ? 0 : seconds / joinDuration(1, unit));
  const id = `dur-${Math.random().toString(36).slice(2)}`;

  // parts: the three fields keep what was typed (90 minutes stay 90 while typing);
  // leaving a field carries over (1 h 30 min), and a value from outside is split anew.
  const PARTS = ['hours', 'minutes', 'seconds'] as const;
  const SIZE = { hours: 3600, minutes: 60, seconds: 1 };
  const split = (total: number) => {
    const n = Math.max(0, Math.round(total));
    return { hours: Math.floor(n / 3600), minutes: Math.floor((n % 3600) / 60), seconds: n % 60 };
  };
  const sum = (p: Record<(typeof PARTS)[number], number>) => p.hours * 3600 + p.minutes * 60 + p.seconds;
  // svelte-ignore state_referenced_locally
  let typed = $state(split(seconds));
  $effect(() => {
    if (parts && sum(typed) !== seconds) typed = split(seconds);
  });
  function setPart(part: (typeof PARTS)[number], e: Event) {
    const n = Number((e.currentTarget as HTMLInputElement).value);
    typed = { ...typed, [part]: Number.isFinite(n) && n > 0 ? Math.floor(n) : 0 };
    seconds = sum(typed);
  }
  const carry = () => (typed = split(seconds));

  function setAmount(e: Event) {
    const raw = (e.currentTarget as HTMLInputElement).value;
    const n = raw === '' ? 0 : Number(raw);
    seconds = Number.isFinite(n) ? joinDuration(Math.max(0, n), unit) : 0;
  }
  function setUnit(e: Event) {
    const old = amount;
    unit = (e.currentTarget as HTMLSelectElement).value as DurationUnit;
    seconds = joinDuration(old, unit);
  }
</script>

{#if parts}
  <fieldset class="field dur parts">
    <legend>{label}</legend>
    <span class="row">
      {#each PARTS as p (p)}
        <label class="part">
          <input
            type="number"
            min="0"
            step="1"
            inputmode="numeric"
            value={typed[p]}
            oninput={(e) => setPart(p, e)}
            onblur={carry}
            aria-label="{label}: {t(`automations.dur.unit_${p}`)}"
            aria-invalid={issues.length ? 'true' : undefined}
          />
          <span class="meta" aria-hidden="true">{t(`automations.dur.part_${p}`)}</span>
        </label>
      {/each}
    </span>
    {#if hint}<span class="meta">{hint}</span>{/if}
    {#each issues as i (i.path + i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
  </fieldset>
{:else}
  <div class="field dur">
    <span id="{id}-l">{label}</span>
    <span class="row">
      <input type="number" min="0" step="1" value={amount} oninput={setAmount} aria-labelledby="{id}-l" aria-invalid={issues.length ? 'true' : undefined} />
      <select value={unit} onchange={setUnit} aria-label="{label}: {t('automations.dur.unit')}">
        {#each units as u (u)}<option value={u}>{t(`automations.dur.unit_${u}`)}</option>{/each}
      </select>
    </span>
    {#if hint}<span class="meta">{hint}</span>{/if}
    {#each issues as i (i.path + i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
  </div>
{/if}

<style>
  .dur {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 500;
  }
  input {
    width: 6rem;
  }
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    min-width: 0;
  }
  legend {
    padding: 0;
  }
  .parts .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .part {
    display: grid;
    gap: 2px;
    font-weight: 400;
  }
  .part input {
    width: 5rem;
  }
</style>
