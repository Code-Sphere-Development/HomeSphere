<script lang="ts">
  import { untrack } from 'svelte';
  import SandboxFrame from '$lib/components/SandboxFrame.svelte';
  import { mountCustomWidget, type MountedWidget } from './adapter';
  import type { WidgetProps } from './contract';
  import type { SandboxedWidget } from './registry';

  /**
   * Renders a foreign widget: its custom element with the widget inputs as
   * properties, set again whenever one of them changes. A sandboxed widget
   * (sandbox set) runs in the sandbox frame instead, with the same inputs
   * and its host behind the frame's bridge.
   */
  let {
    element,
    sandbox,
    config,
    bound,
    size,
    formFactor,
    readOnly,
    host
  }: WidgetProps & { element: string; sandbox?: SandboxedWidget } = $props();

  // The element is created anew only when its name changes (a derived
  // value notifies only on change), never because other props were set.
  const name = $derived(element);
  const sandboxed = $derived(sandbox !== undefined);
  let target = $state<HTMLDivElement>();
  let mounted = $state.raw<MountedWidget>();

  $effect(() => {
    const el = target;
    const elementName = name;
    if (!el || sandboxed) return;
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

  // A failing frame shows the tile's error notice (its error boundary).
  let frameError = $state('');
  $effect(() => {
    if (frameError) throw new Error(`sandboxed widget failed: ${frameError}`);
  });
  const capabilityIds = $derived(bound.map((b) => b.cap.id));
</script>

{#if sandbox}
  <div class="custom-widget">
    <SandboxFrame
      kind="widget"
      origin={sandbox.origin}
      script={sandbox.script}
      {element}
      widgetType={sandbox.widgetType}
      {capabilityIds}
      widgetProps={{ config, bound, size, formFactor, readOnly }}
      {host}
      onError={(message) => (frameError = message || 'error')}
    />
  </div>
{:else}
  <div class="custom-widget" bind:this={target}></div>
{/if}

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
