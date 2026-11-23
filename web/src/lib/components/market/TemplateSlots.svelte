<script lang="ts">
  import { locale, t } from '$lib/i18n';
  import { localized } from '$lib/plugins';
  import type { Area, Device } from '$lib/devices';
  import { missingSlots, slotOptions, type TemplateSlot } from '$lib/market';
  import type { Floor } from '$lib/floors';
  import AreaOptions from '$lib/components/AreaOptions.svelte';

  /**
   * The slot step of a marketplace template: one choice per slot (areas
   * grouped by floor, devices and capabilities by area, then name). Optional slots can
   * stay empty; the missing required ones are named below.
   */
  let {
    name,
    slots,
    assigned = $bindable(),
    devices,
    areas,
    floors = []
  }: { name: string; slots: TemplateSlot[]; assigned: Record<string, string>; devices: Device[]; areas: Area[]; floors?: Floor[] } = $props();

  const missing = $derived(missingSlots(slots, assigned));
  const slotLabel = (s: TemplateSlot) => localized(s.label, $locale) || s.id;
</script>

<p>{t('market.template.step_intro', { name })}</p>
{#each slots as s (s.id)}
  {@const options = slotOptions(s, devices, areas, $locale)}
  <label class="field">
    <span>
      {slotLabel(s)}
      <span class="meta">({t(`market.template.kinds.${s.kind}`)}{s.optional ? `, ${t('market.template.optional')}` : ''})</span>
    </span>
    <select bind:value={assigned[s.id]} required={!s.optional} disabled={options.length === 0}>
      <option value="">{s.optional ? t('market.template.leave_empty') : t('market.template.choose')}</option>
      {#if s.kind === 'area'}
        <AreaOptions {areas} {floors} />
      {:else}
        {#each options as o (o.id)}<option value={o.id}>{o.label}</option>{/each}
      {/if}
    </select>
    {#if options.length === 0}<span class="meta">{t('market.template.none_options')}</span>{/if}
  </label>
{/each}
{#if missing.length > 0}
  <p class="meta" role="status">{t('market.template.missing', { slots: missing.map(slotLabel).join(', ') })}</p>
{/if}
