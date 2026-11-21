<script lang="ts">
  import { untrack } from 'svelte';
  import { mountCustomWidget, type MountedWidget } from './adapter';
  import type { WidgetProps } from './contract';

  /**
   * Renders a foreign widget: its custom element with the widget inputs as
   * properties, set again whenever one of them changes.
   */
  let { element, config, bound, size, formFactor, readOnly, host }: WidgetProps & { element: string } = $props();

  // The element is created anew only when its name changes (a derived
  // value notifies only on change), never because other props were set.
  const name = $derived(element);
  let target = $state<HTMLDivElement>();
  let mounted = $state.raw<MountedWidget>();

  $effect(() => {
    const el = target;
    const elementName = name;
    if (!el) return;
    const m = mountCustomWidget(
      el,
      elementName,
      untrack(() => ({ config, bound, size, formFactor, readOnly, host }))
    );
    mounted = m;
    return () => {
      m.destroy();
      mounted = undefined;
    };
  });

  $effect(() => {
    const props = { config, bound, size, formFactor, readOnly, host };
    mounted?.update(props);
  });
</script>

<div class="custom-widget" bind:this={target}></div>

<style>
  .custom-widget {
    height: 100%;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .custom-widget > :global(*) {
    display: block;
    height: 100%;
  }
</style>
