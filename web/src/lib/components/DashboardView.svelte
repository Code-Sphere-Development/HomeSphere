<script lang="ts">
  import type { CapRef, Layout } from '$lib/dashboards';
  import type { Device } from '$lib/devices';
  import type { HealthReport } from '$lib/health';
  import { t } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import CapabilityControl from './controls/CapabilityControl.svelte';
  import HealthWidget from './HealthWidget.svelte';
  import Icon from './Icon.svelte';

  /** Renders a dashboard layout for the current form factor. */
  let {
    layout,
    caps,
    devices,
    health = null
  }: { layout: Layout; caps: Map<string, CapRef>; devices: Device[]; health?: HealthReport | null } = $props();
</script>

{#if layout.sections.length === 0}
  <p class="meta">{t('dashboard.empty')}</p>
{/if}
{#each layout.sections as section, si (si)}
  <section class="section">
    {#if section.title || section.area_id === ''}
      <h2>{section.title || (layout.sections.length > 1 ? t('dashboard.no_area') : '')}</h2>
    {/if}
    <div class="grid" class:compact={section.compact}>
      {#each section.widgets as w, wi (wi)}
        {@const ref = w.capability_id ? caps.get(w.capability_id) : undefined}
        {#if (w.kind === 'capability' || w.kind === 'group') && ref}
          <article class="card">
            <h3>
              <Icon path={iconPath(null, ref.cap.display_type)} />
              <span>
                {ref.device.name}
                {#if ref.device.capabilities.length > 1 && ref.cap.name}<span class="meta">· {ref.cap.name}</span>{/if}
              </span>
            </h3>
            <CapabilityControl cap={ref.cap} readOnly={w.read_only} isGroup={w.kind === 'group' || ref.device.is_group} />
          </article>
        {:else if (w.kind === 'health_summary' || w.kind === 'health_list') && health}
          <article class="card wide">
            <HealthWidget kind={w.kind === 'health_summary' ? 'summary' : 'list'} report={health} {devices} />
          </article>
        {:else if w.kind === 'placeholder'}
          <article class="card wide"><p class="meta">{t('dashboard.placeholder')}</p></article>
        {/if}
      {/each}
    </div>
  </section>
{/each}

<style>
  .section + .section {
    margin-top: 1.5rem;
  }
  h2 {
    font-size: 1.05rem;
    margin: 0 0 0.6rem;
  }
  h2:empty {
    display: none;
  }
  h3 {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin: 0 0 0.5rem;
    font-size: 1rem;
  }
  .grid {
    display: grid;
    gap: 0.75rem;
    grid-template-columns: repeat(auto-fill, minmax(16rem, 1fr));
  }
  .grid.compact {
    grid-template-columns: 1fr;
  }
  .wide {
    grid-column: 1 / -1;
  }
</style>
