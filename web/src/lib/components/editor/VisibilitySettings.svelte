<script lang="ts">
  import { loadDevices, type Capability } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { parseValue, visibleIfOf, VISIBLE_OPS, type VisibleIf } from '$lib/visibility';
  import { presetsFor, valueInput } from '$lib/visibility-values';
  import { deviceChoices } from '$lib/widgets/choices';
  import type { Choice } from '$lib/admin/schema';

  /**
   * The "Sichtbarkeit" section of the widget settings (tiles and info chips):
   * show the widget only while a capability's value compares true. The
   * value is chosen among what the capability can report (timer: running /
   * paused / ready, switch: on / off, select: its options, number: with its
   * unit); free text stays as the fallback and for stored values it does not
   * know. A chip bound to one capability also offers one click presets.
   * The stored format is unchanged: `{capability_id, op, value}`.
   */
  let {
    widget,
    chipCapId = '',
    value = $bindable(null),
    invalid = $bindable(false)
  }: {
    /** The widget (or chip) whose condition is edited. */
    widget: { visible_if?: unknown };
    /** The one capability a chip is bound to (for the presets); "" for tiles and chips without one. */
    chipCapId?: string;
    /** The condition as it would be saved (null: none, or not complete). */
    value?: VisibleIf | null;
    /** The condition is on but its value is missing or not a number where one is needed. */
    invalid?: boolean;
  } = $props();

  // svelte-ignore state_referenced_locally
  const start = visibleIfOf(widget);
  // svelte-ignore state_referenced_locally
  let on = $state(!!start);
  // svelte-ignore state_referenced_locally
  let cap = $state(start?.capability_id ?? '');
  // svelte-ignore state_referenced_locally
  let op = $state<VisibleIf['op']>(start?.op ?? 'eq');
  // svelte-ignore state_referenced_locally
  let text = $state(start ? String(start.value) : '');
  /** "Other value …" was chosen: free text although the capability has known values. */
  let freeText = $state(false);

  let caps = $state<Capability[] | null>(null);
  let capChoices = $state<Choice[]>([]);
  $effect(() => {
    if (!on && !chipCapId) return;
    if (caps) return;
    let live = true;
    loadDevices().then(
      (d) => {
        if (!live) return;
        caps = d.flatMap((x) => x.capabilities);
        capChoices = deviceChoices(d).capability;
      },
      () => live && ((caps = []), (capChoices = []))
    );
    return () => (live = false);
  });

  const selected = $derived(caps?.find((c) => c.id === cap));
  const input = $derived(valueInput(selected));
  const options = $derived(input.kind === 'choices' ? input.options : []);
  const known = $derived(options.some((o) => o.value === text));
  const useChoices = $derived(input.kind === 'choices' && !freeText);
  // Number input only while the stored value is a number (else the text stays editable).
  const useNumber = $derived(input.kind === 'number' && (text.trim() === '' || typeof parseValue(text) === 'number'));
  const numeric = $derived(op === 'gt' || op === 'lt');
  const bad = $derived(on && (text.trim() === '' || (numeric && typeof parseValue(text) !== 'number')));
  const cond = $derived<VisibleIf | null>(on && cap && !bad ? { capability_id: cap, op, value: parseValue(text) } : null);
  // The comparisons that make sense for the input (choices: is / is not; a stored other one stays).
  const ops = $derived(input.kind === 'choices' ? VISIBLE_OPS.filter((o) => o === 'eq' || o === 'ne' || o === op) : VISIBLE_OPS);
  $effect(() => {
    value = cond;
    invalid = bad;
  });

  const presets = $derived(presetsFor(chipCapId ? caps?.find((c) => c.id === chipCapId) : undefined));

  function usePreset(p: { op: VisibleIf['op']; value: string }) {
    on = true;
    cap = chipCapId;
    op = p.op;
    text = p.value;
    freeText = false;
  }

  function chooseCap(id: string) {
    cap = id;
    freeText = false;
    // A new capability starts with a value it can have (choices) or an empty one.
    const next = valueInput(caps?.find((c) => c.id === id));
    if (next.kind === 'choices' && !next.options.some((o) => o.value === text)) text = next.options[0]?.value ?? '';
    else if (next.kind === 'number' && typeof parseValue(text) !== 'number') text = '';
  }
</script>

<h3 class="group-title">{t('editor.visibility.title')}</h3>
{#if presets.length > 0}
  <div class="presets" role="group" aria-label={t('editor.visibility.preset.title')}>
    {#each presets as p (p.id)}
      <button type="button" class="secondary preset" aria-pressed={on && cap === chipCapId && op === p.op && text === p.value} onclick={() => usePreset(p)}>{p.label}</button>
    {/each}
  </div>
{/if}
<label class="inline">
  <input type="checkbox" bind:checked={on} />
  <span>{t('editor.visibility.enable')}</span>
</label>
{#if on}
  <div class="vis">
    <label class="field">
      <span>{t('editor.visibility.capability')}</span>
      <select value={cap} onchange={(e) => chooseCap(e.currentTarget.value)}>
        {#if !capChoices.some((c) => c.value === cap)}<option value={cap}>{cap || t('editor.visibility.choose')}</option>{/if}
        {#each capChoices as c (c.value)}<option value={c.value}>{c.label}</option>{/each}
      </select>
    </label>
    <div class="vis-cmp">
      <label class="field">
        <span>{t('editor.visibility.op')}</span>
        <select value={op} onchange={(e) => (op = e.currentTarget.value as VisibleIf['op'])}>
          {#each ops as o (o)}<option value={o}>{t(`editor.visibility.ops.${o}`)}</option>{/each}
        </select>
      </label>
      <label class="field">
        <span>{t('editor.visibility.value')}</span>
        {#if useChoices}
          <select
            value={freeText ? '' : text}
            aria-invalid={bad ? 'true' : undefined}
            onchange={(e) => {
              if (e.currentTarget.value === '\u0000other') freeText = true;
              else text = e.currentTarget.value;
            }}
          >
            {#if !known}<option value={text}>{text || t('editor.visibility.choose')}</option>{/if}
            {#each options as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
            <option value={'\u0000other'}>{t('editor.visibility.other_value')}</option>
          </select>
        {:else if useNumber && input.kind === 'number'}
          <span class="with-unit">
            <input type="number" step="any" inputmode="decimal" autocomplete="off" value={text} oninput={(e) => (text = e.currentTarget.value)} aria-invalid={bad ? 'true' : undefined} />
            {#if input.unit}<span class="unit" title={t('editor.visibility.unit_hint', { unit: input.unit })}>{input.unit}</span>{/if}
          </span>
        {:else}
          <input type="text" autocomplete="off" bind:value={text} aria-invalid={bad ? 'true' : undefined} />
        {/if}
      </label>
    </div>
    <p class="meta">{t('editor.visibility.hint')}</p>
    {#if bad}<p class="error" role="alert">{numeric ? t('editor.visibility.need_number') : t('editor.visibility.need_value')}</p>{/if}
  </div>
{/if}

<style>
  .group-title {
    margin: var(--space-2) 0 calc(var(--space-1) * -1);
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .presets {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .preset {
    min-height: 2.75rem;
    text-align: start;
  }
  .preset[aria-pressed='true'] {
    border-color: var(--color-accent);
    background: var(--color-accent-soft);
  }
  .vis {
    display: grid;
    gap: var(--space-3);
  }
  .vis-cmp {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: var(--space-2);
  }
  .field {
    display: grid;
    gap: 0.25rem;
    font-size: 0.9rem;
  }
  .with-unit {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .with-unit input {
    flex: 1 1 auto;
    min-width: 0;
  }
  .unit {
    color: var(--color-text-muted);
  }
  label.inline {
    display: flex;
    align-items: center;
    gap: 0.6rem;
  }
  p {
    margin: 0;
  }
  @media (max-width: 30rem) {
    .vis-cmp {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
