<script lang="ts">
  import type { ControlProps } from './types';

  /** Fallback: the reported attributes, read only. */
  let { current }: ControlProps = $props();

  const entries = $derived(
    current.reported !== null && typeof current.reported === 'object' && !Array.isArray(current.reported)
      ? Object.entries(current.reported as Record<string, unknown>).sort(([a], [b]) => a.localeCompare(b))
      : []
  );
</script>

{#if entries.length > 0}
  <dl>
    {#each entries as [k, v] (k)}
      <dt>{k}</dt>
      <dd>{typeof v === 'object' ? JSON.stringify(v) : String(v)}</dd>
    {/each}
  </dl>
{:else if current.reported != null}
  <p class="value">{JSON.stringify(current.reported)}</p>
{/if}

<style>
  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 0.15rem 0.75rem;
    margin: 0;
    font-size: 0.9rem;
  }
  dt {
    color: var(--color-text-muted);
  }
  dd {
    margin: 0;
    word-break: break-word;
  }
</style>
