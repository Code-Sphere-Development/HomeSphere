<script lang="ts">
  import { formatDate, t } from '$lib/i18n';

  /**
   * The disclosure of a grouped health row: a button "N Werte" (aria-expanded)
   * and, opened, every single problem with the value's name and its own
   * times. Plain text only.
   */
  let { members, name, id }: { members: { capability_id?: string; since: string; detail?: Record<string, unknown> | null }[]; name: (capabilityId?: string) => string; id: string } = $props();

  let open = $state(false);
  const seen = (d?: Record<string, unknown> | null) => (typeof d?.last_seen_at === 'string' ? d.last_seen_at : '');
</script>

<button type="button" class="link toggle" aria-expanded={open} aria-controls={id} onclick={() => (open = !open)}>
  <span aria-hidden="true">{open ? '▾' : '▸'}</span>
  {t('health.grouped_values', { count: members.length })}
</button>
{#if open}
  <ul {id} class="members">
    {#each members as m, i (m.capability_id ?? i)}
      <li>
        <span class="mname">{name(m.capability_id)}</span>
        <span class="meta">({t('health.since', { time: formatDate(new Date(m.since)) })}{#if seen(m.detail)}, {t('health.last_seen', { time: formatDate(new Date(seen(m.detail))) })}{/if})</span>
      </li>
    {/each}
  </ul>
{/if}

<style>
  .toggle {
    font: inherit;
    padding: 0;
    min-height: 1.5rem;
  }
  .members {
    margin: 0.25rem 0 0;
    padding-left: 1.2rem;
    display: grid;
    gap: 0.15rem;
    font-size: var(--font-size-s);
  }
</style>
