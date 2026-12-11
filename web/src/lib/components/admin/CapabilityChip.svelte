<script lang="ts">
  import type { AdminCapability } from '$lib/admin/types';
  import Icon from '$lib/components/Icon.svelte';
  import { bool, currentState, type Capability } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import { describe } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';

  /**
   * "Name Value" next to the main function: a battery or a capability the
   * plugin marked "featured". Warn-coloured (with icon and a word for screen
   * readers) when the reported state has problem: true; without the key it
   * is neutral. Nothing while the viewer's form is not loaded.
   */
  let { cap, view, isGroup = false }: { cap: AdminCapability; view?: Capability; isGroup?: boolean } = $props();

  const current = $derived(view ? currentState(view, $states.get(view.id)) : undefined);
  const text = $derived(view && current ? describe(view, current, t, isGroup).text : '');
  const problem = $derived(current ? bool(current.reported, 'problem') === true : false);
</script>

{#if view && current}
  <span class="chip" class:warn={problem} data-problem={problem ? 'true' : undefined}>
    {#if problem}<Icon path={appIcons.unavailable} size="1em" /><span class="sr-only">{t('admin.devices.chip_problem')}</span>{/if}
    <span class="chip-name">{cap.name}</span> <b>{text}</b>
  </span>
{/if}

<style>
  .chip {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 0.25rem;
    max-width: 100%;
    background: var(--color-surface);
    border: 1px solid var(--color-border-subtle);
    border-radius: 999px;
    padding: 0.25rem 0.7rem;
    font-size: 0.8rem;
    overflow-wrap: anywhere;
  }
  .chip b {
    font-weight: 650;
  }
  .chip.warn {
    color: var(--color-warn);
    border-color: currentColor;
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
