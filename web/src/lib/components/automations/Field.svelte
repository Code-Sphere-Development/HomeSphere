<script lang="ts">
  import type { Snippet } from 'svelte';
  import { issueMessage, type Issue } from '$lib/automations';

  /** A labelled field with the findings of validation shown right below it. */
  let { label, hint = '', issues = [], children }: { label: string; hint?: string; issues?: Issue[]; children: Snippet } = $props();
</script>

<label class="field">
  <span>{label}</span>
  {@render children()}
  {#if hint}<span class="meta">{hint}</span>{/if}
  {#each issues as i (i.path + i.code)}<span class={i.warning ? 'meta warn' : 'error'} role={i.warning ? undefined : 'alert'}>{issueMessage(i)}</span>{/each}
</label>
