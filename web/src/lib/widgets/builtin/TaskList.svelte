<script lang="ts">
  import AllTasks from '$lib/components/tasks/AllTasks.svelte';
  import type { WidgetProps } from '../contract';
  import TaskListSingle from './TaskListSingle.svelte';

  /**
   * `task_list`: the tasks of one list (config list_id), or the combined
   * view "Alle Aufgaben" over several lists: all_lists (every list the
   * viewer may see) or list_ids (a choice of lists; list_id is then
   * ignored). default_list_id is the list new tasks of the combined view
   * go to when none was used before. Both views show only what the
   * viewer's rights allow.
   */
  let props: WidgetProps = $props();

  const config = $derived(props.config);
  const listIds = $derived(Array.isArray(config.list_ids) ? config.list_ids.filter((x): x is string => typeof x === 'string' && x !== '') : []);
  const combined = $derived(config.all_lists === true || listIds.length > 0);
</script>

{#if combined}
  <AllTasks
    t={props.host.t}
    locale={props.host.locale}
    listIds={config.all_lists === true ? [] : listIds}
    defaultListId={typeof config.default_list_id === 'string' ? config.default_list_id : ''}
  />
{:else}
  <TaskListSingle {...props} />
{/if}
