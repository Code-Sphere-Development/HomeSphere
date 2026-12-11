<script lang="ts">
  import Icon from '$lib/components/Icon.svelte';
  import type { LabelPosition } from '../display';

  /**
   * The face of an info chip in the subheader: symbol, then one or more
   * value/label pairs (value large, label small). With `onclick` the chip is
   * a button (info_value opens the details); otherwise it is plain text.
   * `labelPosition`: the label above the value (default) or below it.
   */
  let {
    icon,
    pairs,
    labelPosition = 'above',
    onclick
  }: {
    icon: string;
    pairs: { value: string; label: string }[];
    labelPosition?: LabelPosition;
    onclick?: () => void;
  } = $props();
</script>

{#snippet content()}
  <Icon path={icon} size="1.25em" />
  {#each pairs as p, i (i)}
    <span class="pair" class:below={labelPosition === 'below'}><span class="label">{p.label}</span> <span class="value">{p.value}</span></span>
  {/each}
{/snippet}

{#if onclick}
  <button type="button" class="body action" {onclick}>{@render content()}</button>
{:else}
  <div class="body">{@render content()}</div>
{/if}

<style>
  .body {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-width: 0;
    max-width: 100%;
    min-height: 2.75rem;
    padding: var(--space-1) var(--space-3);
    box-sizing: border-box;
    color: var(--color-text);
    font: inherit;
    text-align: start;
  }
  .body :global(svg) {
    flex: none;
    color: var(--color-text-muted);
  }
  .action {
    width: 100%;
    border: 0;
    border-radius: inherit;
    background: none;
    cursor: pointer;
  }
  .action:hover {
    background: color-mix(in srgb, currentColor 5%, transparent);
  }
  .action:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .pair {
    display: inline-flex;
    flex-direction: column;
    line-height: 1.15;
    min-width: 0;
  }
  /* The label comes first in the source (and for screen readers: "Ø Temperatur 17,7 °C"); below puts it under the value. */
  .pair.below {
    flex-direction: column-reverse;
  }
  .pair + .pair {
    padding-inline-start: var(--space-2);
    border-inline-start: 1px solid var(--color-border);
  }
  .value {
    font-size: var(--font-size-l, 1.125rem);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    /* A long text (an info_value with a long state) must not burst the chip on a narrow phone. */
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .label {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
</style>
