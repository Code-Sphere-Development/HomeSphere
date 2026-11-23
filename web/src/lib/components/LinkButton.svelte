<script lang="ts">
  import type { Snippet } from 'svelte';

  /** A link that looks like a secondary button (page-head actions that open another page). */
  let { href, children }: { href: string; children: Snippet } = $props();
</script>

<a class="link-button" {href}>{@render children()}</a>

<style>
  .link-button {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-height: var(--control-height);
    box-sizing: border-box;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border);
    background: var(--color-surface-raised);
    color: var(--color-text);
    font-weight: 600;
    text-decoration: none;
    box-shadow: 0 1px 1px rgb(0 0 0 / 0.03);
  }
  .link-button:hover {
    border-color: color-mix(in srgb, var(--color-text) 30%, var(--color-border));
  }
</style>
