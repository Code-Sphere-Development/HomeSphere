<script lang="ts">
  /** A small status plaque: the word says it, the tone only underlines it (never colour alone). */
  let { text, tone = 'neutral' }: { text: string; tone?: 'neutral' | 'accent' | 'ok' | 'warn' | 'problem' } = $props();
</script>

<span class="badge {tone}">{text}</span>

<style>
  .badge {
    display: inline-flex;
    align-items: center;
    padding: 1px var(--space-2);
    border-radius: 999px;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    color: var(--color-text-muted);
    font-size: var(--font-size-xs);
    font-weight: 650;
    line-height: 1.4;
    white-space: nowrap;
  }
  .accent {
    border-color: transparent;
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  .ok {
    border-color: color-mix(in srgb, var(--color-ok) 45%, transparent);
    background: color-mix(in srgb, var(--color-ok) 12%, transparent);
    color: var(--color-ok);
  }
  .warn {
    border-color: color-mix(in srgb, var(--color-warn) 45%, transparent);
    background: color-mix(in srgb, var(--color-warn) 12%, transparent);
    color: var(--color-warn);
  }
  .problem {
    border-color: color-mix(in srgb, var(--color-problem) 45%, transparent);
    background: color-mix(in srgb, var(--color-problem) 12%, transparent);
    color: var(--color-problem);
  }
</style>
