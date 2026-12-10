<script lang="ts">
  import { t } from '$lib/i18n';
  import { issuesAt, missingIds, str, type Node } from '$lib/automations';
  import Field from './Field.svelte';
  import { getEnv } from './env.svelte';

  /** The room (area_id) a node targets; a room that is gone stays listed as unknown. */
  let { node = $bindable(), path }: { node: Node; path: string } = $props();

  const env = getEnv();
  const id = $derived(str(node, 'area_id'));
  const unknown = $derived(env.loaded.areas ? missingIds(id ? [id] : [], env.areas) : []);
</script>

<Field label={t('automations.fields.area_id')} issues={issuesAt(env.issues, path, 'area_id')}>
  <select value={id} onchange={(e) => (node.area_id = e.currentTarget.value)}>
    <option value="">{t('automations.choose')}</option>
    {#each env.areas as a (a.id)}<option value={a.id}>{a.label}</option>{/each}
    {#each unknown as u (u)}<option value={u}>{t('automations.unknown_option', { id: u })}</option>{/each}
  </select>
</Field>
{#if env.loaded.areas && env.areas.length === 0}<p class="meta">{t('automations.no_areas')}</p>{/if}
