<script lang="ts">
  import { t } from '$lib/i18n';
  import { issuesAt, missingIds, str, type Node } from '$lib/automations';
  import Field from './Field.svelte';
  import { getEnv } from './env.svelte';

  /** The timer a node names (timer_id): a choice among the timer helpers; a timer that is gone stays listed as unknown. */
  let { node = $bindable(), path }: { node: Node; path: string } = $props();

  const env = getEnv();
  const id = $derived(str(node, 'timer_id'));
  const unknown = $derived(env.loaded.timers ? missingIds(id ? [id] : [], env.timers) : []);
</script>

<Field label={t('automations.fields.timer_id')} issues={issuesAt(env.issues, path, 'timer_id')}>
  <select value={id} onchange={(e) => (node.timer_id = e.currentTarget.value)}>
    <option value="">{t('automations.choose')}</option>
    {#each env.timers as tm (tm.id)}<option value={tm.id}>{tm.name}</option>{/each}
    {#each unknown as u (u)}<option value={u}>{t('automations.unknown_option', { id: u })}</option>{/each}
  </select>
</Field>
{#if env.loaded.timers && env.timers.length === 0}<p class="meta">{t('automations.no_timers')}</p>{/if}
