<script lang="ts">
  import { t } from '$lib/i18n';
  import { issueMessage, type Issue } from '$lib/automations';

  /**
   * A script (JavaScript, run by the core with the rule's owner as actor): a code
   * field with line numbers. The core compiles the script on saving; its error
   * (with the line) is shown right below the field.
   */
  let { source = $bindable(''), label, issues = [] }: { source?: string; label: string; issues?: Issue[] } = $props();

  const id = `script-${Math.random().toString(36).slice(2)}`;
  const lines = $derived(Math.max(1, source.split('\n').length));
  let numbers = $state<HTMLElement>();

  function sync(e: Event) {
    if (numbers) numbers.scrollTop = (e.currentTarget as HTMLTextAreaElement).scrollTop;
  }
</script>

<div class="field script">
  <span id="{id}-l">{label}</span>
  <div class="code" class:bad={issues.length > 0}>
    <pre class="nums" aria-hidden="true" bind:this={numbers}>{Array.from({ length: lines }, (_, i) => i + 1).join('\n')}</pre>
    <textarea
      bind:value={source}
      onscroll={sync}
      rows={Math.min(Math.max(lines, 4), 18)}
      spellcheck="false"
      autocapitalize="off"
      autocomplete="off"
      wrap="off"
      aria-labelledby="{id}-l"
      aria-invalid={issues.length ? 'true' : undefined}
    ></textarea>
  </div>
  <span class="meta">{t('automations.script_hint')}</span>
  {#each issues as i (i.path + i.code)}<span class="ae-code {i.warning ? 'meta warn' : 'error'}" role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
</div>

<style>
  .script {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 500;
  }
  .code {
    display: grid;
    grid-template-columns: auto 1fr;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-sunken);
    overflow: hidden;
  }
  .code.bad {
    border-color: var(--color-problem);
  }
  .nums,
  textarea {
    font-family: ui-monospace, monospace;
    font-size: var(--font-size-s);
    line-height: 1.5;
    margin: 0;
    padding: var(--space-2);
  }
  .nums {
    text-align: right;
    color: var(--color-text-muted);
    overflow: hidden;
    user-select: none;
    border-right: 1px solid var(--color-border);
  }
  textarea {
    border: 0;
    border-radius: 0;
    background: transparent;
    resize: vertical;
    min-width: 0;
    white-space: pre;
    overflow: auto;
  }
</style>
