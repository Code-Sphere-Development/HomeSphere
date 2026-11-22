<script lang="ts">
  import { t } from '$lib/i18n';
  import { issuesAt, newNode, num, type Node } from '$lib/automations';
  import ActionEditor from './ActionEditor.svelte';
  import ConditionEditor from './ConditionEditor.svelte';
  import DurationInput from './DurationInput.svelte';
  import { getEnv } from './env.svelte';

  /**
   * The definition of a state rule: while the condition holds the target is
   * commanded (after the delay), otherwise the else target, if there is one.
   * The engine sends nothing when the target already is in the right state.
   */
  let { definition = $bindable() }: { definition: Record<string, any> } = $props();

  const env = getEnv();
  const delayIssues = $derived(issuesAt(env.issues, 'delay_seconds'));
  const withType = (n: Node | null | undefined): Node => ({ ...(n ?? {}), type: 'command' });
</script>

<section class="card ae-section" data-testid="state-rule">
  <h2>{t('automations.state_condition')}</h2>
  <p class="meta">{t('automations.state_condition_hint')}</p>
  {#if definition.condition}<ConditionEditor bind:node={definition.condition} path="condition" />{/if}
</section>

<section class="card ae-section">
  <h2>{t('automations.state_target')}</h2>
  <p class="meta">{t('automations.state_target_hint')}</p>
  {#if definition.target}<ActionEditor bind:node={definition.target} path="target" lockType />{/if}
  <DurationInput bind:seconds={() => num(definition, 'delay_seconds'), (v) => (definition.delay_seconds = v)} label={t('automations.fields.delay_seconds')} hint={t('automations.delay_hint')} issues={delayIssues} />
</section>

<section class="card ae-section">
  <h2>{t('automations.state_else')}</h2>
  {#if definition.else_target}
    <ActionEditor bind:node={definition.else_target} path="else_target" lockType />
    <button type="button" class="secondary" onclick={() => (definition.else_target = null)}>{t('automations.remove_else')}</button>
  {:else}
    <p class="meta">{t('automations.state_else_hint')}</p>
    <button type="button" class="secondary" onclick={() => (definition.else_target = withType(newNode('action', 'command')))}>+ {t('automations.add_else_target')}</button>
  {/if}
</section>
