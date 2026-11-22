<script lang="ts">
  import { t } from '$lib/i18n';
  import { issueMessage, joinDuration, splitDuration, type DurationUnit, type Issue } from '$lib/automations';

  /** A duration in seconds, entered as an amount and a unit (the largest unit that divides it evenly is shown). */
  let {
    seconds = $bindable(0),
    label,
    units = ['seconds', 'minutes', 'hours', 'days'],
    issues = [],
    hint = ''
  }: { seconds?: number; label: string; units?: DurationUnit[]; issues?: Issue[]; hint?: string } = $props();

  // The unit sticks while the amount changes (an amount of 0 would otherwise reset it).
  // svelte-ignore state_referenced_locally
  let unit = $state<DurationUnit>(splitDuration(seconds).unit);
  const amount = $derived(seconds === 0 ? 0 : seconds / joinDuration(1, unit));
  const id = `dur-${Math.random().toString(36).slice(2)}`;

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
</style>
