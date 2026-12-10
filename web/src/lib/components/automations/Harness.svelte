<script lang="ts">
  // Test harness: one editor on a node held in state, with the node's JSON next to it.
  import type { CapRef, Node } from '$lib/automations';
  import ActionEditor from './ActionEditor.svelte';
  import ConditionEditor from './ConditionEditor.svelte';
  import TriggerEditor from './TriggerEditor.svelte';
  import { byName, EditorEnv, setEnv, type AutomationRef, type AreaRef, type TimerRef, type CalendarRef, type PersonRef, type TaskListRef, type UserRef, type TaskRef } from './env.svelte';

  let {
    kind,
    initial,
    caps = [],
    ownerIsAdmin = true,
    persons = [],
    users = [{ id: 'u1', display_name: 'Anna', is_admin: false, disabled: false }],
    taskLists = [],
    tasks = {},
    calendars = [],
    automations = [],
    timers = [],
    areas = [],
    triggerIds = [],
    ruleKind = 'event'
  }: {
    kind: 'trigger' | 'condition' | 'action';
    initial: Node;
    caps?: CapRef[];
    ownerIsAdmin?: boolean;
    persons?: PersonRef[];
    users?: UserRef[];
    taskLists?: TaskListRef[];
    tasks?: Record<string, TaskRef[]>;
    calendars?: CalendarRef[];
    automations?: AutomationRef[];
    timers?: TimerRef[];
    areas?: AreaRef[];
    triggerIds?: string[];
    ruleKind?: 'event' | 'state';
  } = $props();

  const env = new EditorEnv();
  // svelte-ignore state_referenced_locally
  env.caps = caps;
  // svelte-ignore state_referenced_locally
  env.ownerIsAdmin = ownerIsAdmin;
  // svelte-ignore state_referenced_locally
  env.users = users;
  // svelte-ignore state_referenced_locally
  env.persons = byName(persons, (p) => p.name);
  // svelte-ignore state_referenced_locally
  env.taskLists = taskLists;
  // svelte-ignore state_referenced_locally
  env.tasks = tasks;
  // svelte-ignore state_referenced_locally
  env.calendars = byName(calendars, (c) => c.name);
  // svelte-ignore state_referenced_locally
  env.automations = byName(automations, (a) => a.name);
  env.loaded.automations = true;
  // svelte-ignore state_referenced_locally
  env.timers = byName(timers, (x) => x.name);
  env.loaded.timers = true;
  // svelte-ignore state_referenced_locally
  env.areas = areas;
  env.loaded.areas = true;
  // svelte-ignore state_referenced_locally
  env.triggerIds = triggerIds;
  // svelte-ignore state_referenced_locally
  env.ruleKind = ruleKind;
  setEnv(env);
  // svelte-ignore state_referenced_locally
  let node = $state<Node>(JSON.parse(JSON.stringify(initial)));
</script>

{#if kind === 'trigger'}
  <TriggerEditor bind:node path="triggers[0]" />
{:else if kind === 'condition'}
  <ConditionEditor bind:node path="conditions[0]" />
{:else}
  <ActionEditor bind:node path="actions[0]" />
{/if}
<output data-testid="json">{JSON.stringify(node)}</output>
