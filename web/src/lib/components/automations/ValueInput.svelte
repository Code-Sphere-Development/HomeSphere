<script lang="ts">
  import { t } from '$lib/i18n';
  import { valueKind, valueLabel, type CapRef, type Issue, issueMessage } from '$lib/automations';

  /**
   * The value of a capability's state in the form that fits its type: on/off,
   * locked/unlocked, one of its options or a number; free text otherwise.
   * An empty choice (optional) removes the value.
   */
  let {
    value = $bindable(),
    cap,
    label,
    optional = false,
    numeric = false,
    issues = []
  }: { value?: unknown; cap?: CapRef; label: string; optional?: boolean; numeric?: boolean; issues?: Issue[] } = $props();

  const kind = $derived(numeric ? ({ kind: 'number', unit: '' } as const) : valueKind(cap));
  const text = $derived(value === undefined || value === null ? '' : String(value));
  const words = $derived(kind.kind === 'onoff' ? ['on', 'off'] : kind.kind === 'locked' ? ['locked', 'unlocked'] : kind.kind === 'options' ? kind.options : []);
  const id = `val-${Math.random().toString(36).slice(2)}`;

  function set(e: Event) {
    const raw = (e.currentTarget as HTMLInputElement | HTMLSelectElement).value;
    if (raw === '') value = undefined;
    else if (kind.kind === 'number') value = Number.isFinite(Number(raw)) ? Number(raw) : raw;
    else value = raw;
  }
</script>

<div class="field val">
  <span id="{id}-l">{label}</span>
  {#if words.length}
    <select value={text} onchange={set} aria-labelledby="{id}-l" aria-invalid={issues.length ? 'true' : undefined}>
      {#if optional || text === ''}<option value="">{optional ? t('automations.any') : t('automations.choose')}</option>{/if}
      {#if text !== '' && !words.includes(text)}<option value={text}>{text}</option>{/if}
      {#each words as w (w)}<option value={w}>{valueLabel(cap, w)}</option>{/each}
    </select>
  {:else}
    <span class="row">
      <input
        type={kind.kind === 'number' ? 'number' : 'text'}
        step={kind.kind === 'number' ? 'any' : undefined}
        value={text}
        oninput={set}
        aria-labelledby="{id}-l"
        aria-invalid={issues.length ? 'true' : undefined}
        autocomplete="off"
      />
      {#if kind.kind === 'number' && kind.unit}<span class="meta">{kind.unit}</span>{/if}
    </span>
  {/if}
  {#each issues as i (i.path + i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
</div>

<style>
  .val {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 500;
    min-width: 0;
  }
</style>
