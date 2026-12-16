<script lang="ts" module>
  /** One entry of the menu: a button (`onclick`) or a link (`href`). */
  export interface MenuItem {
    label: string;
    onclick?: () => void;
    href?: string;
    /** The destructive entry (red); it still asks for confirmation in its own dialog. */
    danger?: boolean;
    disabled?: boolean;
  }
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import { t } from '$lib/i18n';

  /**
   * The "⋯" menu of a table row: the rarer actions (edit, delete …) behind
   * one button so that the main action stands alone. Accessible as a menu
   * button: Enter, Space and the arrow keys open it; the arrow keys, Home
   * and End move through the entries; Esc closes it and returns the focus
   * to the button, as does a click outside (Tab closes it, too). The list is
   * positioned fixed so the table's scroll container cannot cut it off.
   */
  let {
    items,
    label = t('admin.table.more_actions'),
    name = ''
  }: {
    items: MenuItem[];
    /** The accessible name of the button. */
    label?: string;
    /** What the menu is about (the row), appended to the name: "Weitere Aktionen: Abendlicht". */
    name?: string;
  } = $props();

  const uid = $props.id();
  let open = $state(false);
  let button = $state<HTMLButtonElement>();
  let list = $state<HTMLElement>();
  let pos = $state({ top: 0, right: 0, up: false });

  const fullName = $derived(name ? `${label}: ${name}` : label);
  const entries = () => Array.from(list?.querySelectorAll<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])') ?? []);

  async function show(focus: 'first' | 'last' = 'first') {
    const r = button!.getBoundingClientRect();
    // Under the button, right-aligned with it; above it near the bottom edge of the window.
    const up = r.bottom + 160 > window.innerHeight && r.top > 160;
    pos = { top: up ? r.top : r.bottom, right: Math.max(0, window.innerWidth - r.right), up };
    open = true;
    await tick();
    const all = entries();
    (focus === 'last' ? all[all.length - 1] : all[0])?.focus();
  }

  function close(refocus: boolean) {
    if (!open) return;
    open = false;
    if (refocus) button?.focus();
  }

  function onButtonKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      void show(e.key === 'ArrowUp' ? 'last' : 'first');
    }
  }

  function onListKey(e: KeyboardEvent) {
    const all = entries();
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = (n: number) => {
      e.preventDefault();
      all[(n + all.length) % all.length]?.focus();
    };
    if (e.key === 'ArrowDown') go(i + 1);
    else if (e.key === 'ArrowUp') go(i < 0 ? all.length - 1 : i - 1);
    else if (e.key === 'Home') go(0);
    else if (e.key === 'End') go(all.length - 1);
    else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    } else if (e.key === 'Tab') close(false);
  }

  function pick(item: MenuItem) {
    if (item.disabled) return;
    close(true);
    item.onclick?.();
  }

  /**
   * The list lives directly in <body> while it is open: the cell of a table's
   * actions is sticky and so a stacking context of its own, in which the list
   * would end up under the cells of the rows that follow, whatever its z-index.
   */
  function portal(node: HTMLElement) {
    document.body.appendChild(node);
    return { destroy: () => node.remove() };
  }

  function outside(e: PointerEvent) {
    if (!open) return;
    const n = e.target as Node;
    if (!list?.contains(n) && !button?.contains(n)) close(false);
  }
</script>

<svelte:window onpointerdown={outside} onresize={() => close(false)} onscrollcapture={() => close(false)} />

<span class="menu">
  <button
    type="button"
    class="secondary more"
    aria-haspopup="menu"
    aria-expanded={open}
    aria-controls={open ? `${uid}-list` : undefined}
    aria-label={fullName}
    title={label}
    bind:this={button}
    onclick={() => (open ? close(false) : void show())}
    onkeydown={onButtonKey}
  >
    <span aria-hidden="true">⋯</span>
  </button>
  {#if open}
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions (the menu handles the arrow keys of its entries) -->
    <div
      class="list"
      class:up={pos.up}
      id={`${uid}-list`}
      role="menu"
      tabindex="-1"
      aria-label={fullName}
      style:top="{pos.top}px"
      style:right="{pos.right}px"
      bind:this={list}
      use:portal
      onkeydown={onListKey}
    >
      {#each items as item (item.label)}
        {#if item.href && !item.disabled}
          <a role="menuitem" class="item" class:danger={item.danger} href={item.href} tabindex="-1" onclick={() => close(false)}>{item.label}</a>
        {:else}
          <button
            type="button"
            role="menuitem"
            class="item"
            class:danger={item.danger}
            tabindex="-1"
            aria-disabled={item.disabled ? 'true' : undefined}
            onclick={() => pick(item)}>{item.label}</button
          >
        {/if}
      {/each}
    </div>
  {/if}
</span>

<style>
  .menu {
    display: inline-flex;
  }
  .more {
    font-size: var(--font-size-l);
    line-height: 1;
    padding-inline: var(--space-3);
  }
  .list {
    position: fixed;
    z-index: 60;
    display: grid;
    min-width: 11rem;
    max-width: calc(100vw - 2 * var(--space-3));
    padding: var(--space-1);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-2);
  }
  .list.up {
    transform: translateY(-100%);
  }
  /* Entries: plain rows, not buttons of the usual size and colour. */
  .item {
    display: flex;
    align-items: center;
    min-height: var(--control-height);
    box-sizing: border-box;
    padding: var(--space-2) var(--space-3);
    border: 0;
    border-radius: var(--radius-m);
    background: none;
    color: var(--color-text);
    font: inherit;
    font-weight: 500;
    text-align: left;
    text-decoration: none;
    white-space: nowrap;
    cursor: pointer;
  }
  .item:hover:not([aria-disabled='true']),
  .item:focus-visible {
    background: color-mix(in srgb, var(--color-text) 7%, transparent);
    filter: none;
  }
  .item.danger {
    color: var(--color-problem);
  }
  .item[aria-disabled='true'] {
    opacity: 0.55;
    cursor: not-allowed;
  }
</style>
