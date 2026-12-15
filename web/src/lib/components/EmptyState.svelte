<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '$lib/components/Icon.svelte';

  /**
   * The explained empty state of a page or list: icon, title, a sentence and a
   * slot for the next steps. level picks the heading (2 or 3); null renders the
   * title as bold text for places without a heading of their own (inside tables).
   */
  let {
    icon,
    title,
    text = '',
    level = 2,
    children,
    actions
  }: {
    icon?: string;
    title: string;
    text?: string;
    level?: 2 | 3 | null;
    /** Further content below the sentence (e.g. a list of suggestions). */
    children?: Snippet;
    /** Buttons and links. */
    actions?: Snippet;
  } = $props();
</script>

<div class="empty-state">
  {#if icon}<span class="glyph"><Icon path={icon} size="2rem" /></span>{/if}
  {#if level === 2}<h2>{title}</h2>{:else if level === 3}<h3>{title}</h3>{:else}<p class="title">{title}</p>{/if}
  {#if text}<p class="text">{text}</p>{/if}
  {#if children}<div class="extra">{@render children()}</div>{/if}
  {#if actions}<div class="actions">{@render actions()}</div>{/if}
</div>

<style>
  .empty-state {
    display: grid;
    justify-items: center;
    gap: var(--space-2);
    padding: var(--space-6, 2rem) var(--space-4);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-l, var(--radius-m));
    text-align: center;
    max-width: 100%;
    box-sizing: border-box;
  }
  .glyph {
    color: var(--color-accent);
  }
  h2,
  h3,
  .title {
    margin: 0;
    font-size: 1.1rem;
    font-weight: 700;
  }
  .text {
    margin: 0;
    max-width: 48ch;
    color: var(--color-text-muted);
  }
  .extra {
    width: 100%;
    max-width: 36rem;
    text-align: start;
    margin-block-start: var(--space-3);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: var(--space-2);
    margin-block-start: var(--space-3);
  }
</style>
