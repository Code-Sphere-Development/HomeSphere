<script lang="ts">
  import { t } from '$lib/i18n';
  import { ACTION_TYPES, MAX_DEPTH, newNode, type Node } from '$lib/automations';
  import ActionEditor from './ActionEditor.svelte';

  /** A list of actions with add, move and remove; used for the rule's actions and for the branches of if/choose. */
  let {
    actions = $bindable(),
    path,
    depth = 1,
    label
  }: { actions: Node[]; path: string; depth?: number; label?: string } = $props();

  const nestable = $derived(depth < MAX_DEPTH - 1);

  function add(e: Event) {
    const sel = e.currentTarget as HTMLSelectElement;
    if (!sel.value) return;
    actions = [...actions, newNode('action', sel.value)];
    sel.value = '';
  }
  function move(i: number, dir: -1 | 1) {
    const j = i + dir;
    if (j < 0 || j >= actions.length) return;
    const next = [...actions];
    [next[i], next[j]] = [next[j], next[i]];
    actions = next;
  }
  const remove = (i: number) => (actions = actions.filter((_, k) => k !== i));
</script>

<div class="ae-list" data-testid="action-list">
  {#each actions as _, i (i)}
    <ActionEditor bind:node={actions[i]} path="{path}[{i}]" {depth} onremove={() => remove(i)} onmove={(d) => move(i, d)} first={i === 0} last={i === actions.length - 1} />
  {/each}
  <select onchange={add} aria-label={label ?? t('automations.add_action')}>
    <option value="">+ {label ?? t('automations.add_action')}</option>
    {#each ACTION_TYPES.filter((ty) => nestable || (ty !== 'if' && ty !== 'choose')) as ty (ty)}<option value={ty}>{t(`automations.action_types.${ty}`)}</option>{/each}
  </select>
</div>
