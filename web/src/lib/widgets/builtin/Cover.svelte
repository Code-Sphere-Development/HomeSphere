<script lang="ts">
  import { mdiArrowDown, mdiArrowUp, mdiStop } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { coverCommandLabel } from '$lib/coverKinds';
  import type { WidgetProps } from '../contract';
  import { isReadOnly } from './describe';
  import Tile from './Tile.svelte';

  /** `cover`: "60 % offen"; tap opens or closes; with two rows or more: open, stop and close buttons. */
  let props: WidgetProps = $props();

  const b = $derived(props.bound[0]);
  const s = $derived(b ? props.host.state(b.cap.id) : undefined);
  const buttons = $derived.by(() => {
    if (!b || !s || props.size.h < 2 || isReadOnly(props.readOnly, b.cap)) return [];
    const offered = b.cap.commands ?? [];
    return [
      { name: 'open', icon: mdiArrowUp },
      { name: 'stop', icon: mdiStop },
      { name: 'close', icon: mdiArrowDown }
    ].filter((c) => offered.includes(c.name));
  });
</script>

<Tile {...props}>
  {#snippet children()}
    {#if buttons.length > 0 && b && s}
      <div class="buttons">
        {#each buttons as c (c.name)}
          <button
            type="button"
            class="secondary"
            disabled={s.availability === 'unavailable'}
            onclick={() => void props.host.command(b.cap.id, c.name).catch(() => {})}
          >
            <Icon path={c.icon} size="1.25rem" label={coverCommandLabel(props.host.t, b.cap.display_type, c.name)} />
          </button>
        {/each}
      </div>
    {/if}
  {/snippet}
</Tile>

<style>
  .buttons {
    display: flex;
    gap: var(--space-2);
  }
  .buttons button {
    flex: 1;
    min-height: 2.75rem;
    display: inline-grid;
    place-items: center;
    padding: 0;
  }
</style>
