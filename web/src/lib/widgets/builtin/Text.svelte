<script lang="ts">
  import type { WidgetProps } from '../contract';

  /** `text`: plain text from config.text (never HTML). */
  let { config, size }: WidgetProps = $props();

  const text = $derived(typeof config.text === 'string' ? config.text : '');
</script>

<div class="text" class:big={size.h >= 2}>{text}</div>

<style>
  .text {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    align-items: center;
    white-space: pre-line;
    overflow: auto;
    overflow-wrap: anywhere;
    color: var(--color-text);
    font-size: var(--font-size-m);
    line-height: 1.4;
  }
  .big {
    font-size: var(--font-size-l);
  }
</style>
