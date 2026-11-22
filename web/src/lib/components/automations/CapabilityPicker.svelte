<script lang="ts">
  import { t } from '$lib/i18n';
  import { issueMessage, pickerOptions, type CapRef, type Issue } from '$lib/automations';
  import { getEnv } from './env.svelte';

  /**
   * Picks a capability: sorted by name, filtered by type (or a predicate) and,
   * for long lists, by a search text. The current value stays selectable even if
   * it does not pass the filter or no longer exists (shown as unknown, so a
   * broken reference is visible instead of silently replaced).
   */
  let {
    value = $bindable(''),
    label,
    types,
    accept,
    caps,
    issues = [],
    optional = false
  }: {
    value?: string;
    label: string;
    types?: string[];
    accept?: (c: CapRef) => boolean;
    caps?: CapRef[];
    issues?: Issue[];
    optional?: boolean;
  } = $props();

  const env = getEnv();
  const id = `cap-${Math.random().toString(36).slice(2)}`;
  let query = $state('');

  const all = $derived(caps ?? env.caps);
  const options = $derived(pickerOptions(all, { types, accept, query, keep: value }));
  const total = $derived(pickerOptions(all, { types, accept }).length);
  const known = $derived(all.some((c) => c.id === value));
  const typeName = (c: CapRef) => {
    const key = `display_types.${c.display_type || c.type}`;
    const s = t(key);
    return s === key ? c.type : s;
  };
</script>

<div class="field picker">
  <span id="{id}-l">{label}</span>
  {#if total > 8}
    <input type="search" bind:value={query} placeholder={t('common.search')} aria-label="{label}: {t('common.search')}" autocomplete="off" />
  {/if}
  <select {value} onchange={(e) => (value = e.currentTarget.value)} aria-labelledby="{id}-l" aria-invalid={issues.length ? 'true' : undefined}>
    {#if optional || !value}<option value="">{optional ? t('automations.any') : t('automations.choose')}</option>{/if}
    {#if value && !known}<option {value}>{t('automations.unknown_capability')} ({value})</option>{/if}
    {#each options as c (c.id)}
      <option value={c.id}>{c.label} ({typeName(c)})</option>
    {/each}
  </select>
  {#each issues as i (i.path + i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
</div>

<style>
  .picker {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 500;
    min-width: 0;
  }
  select {
    min-width: 0;
    max-width: 100%;
  }
</style>
