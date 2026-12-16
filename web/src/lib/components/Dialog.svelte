<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';

  /**
   * A modal dialog: Escape cancels, focus moves into it and back afterwards.
   * wide: room for full controls (details overlay); closable: a close button
   * in the header. A dialog opened inside another one handles its keys alone.
   * The content always sits in a padded body whose fields fill its width.
   * footer: buttons in a bar that stays visible while the body scrolls; such
   * a dialog fills a phone screen as a sheet. backdropCancel: a click beside
   * the dialog cancels, too. sheet: on a phone the dialog is a sheet from the
   * bottom, only as high as its content (at most 90 % of the screen, the body
   * scrolls inside) instead of a full-screen page; wide screens are unchanged.
   * fill: (with a footer) a fixed-height frame whose body neither pads nor
   * scrolls: the content lays itself out and scrolls its own panes.
   */
  let {
    title,
    titleContent,
    headActions,
    oncancel,
    children,
    footer,
    wide = false,
    xwide = false,
    closable = false,
    backdropCancel = false,
    sheet = false,
    fill = false,
    focusBox = false
  }: {
    title: string;
    /** Optional rich heading (e.g. with a link); title stays the accessible name. */
    titleContent?: Snippet;
    /** Optional controls in the header, left of the close button (the media player's on/off switch). */
    headActions?: Snippet;
    oncancel: () => void;
    children: Snippet;
    footer?: Snippet;
    wide?: boolean;
    /** A gallery: room for a grid of cards. */
    xwide?: boolean;
    closable?: boolean;
    backdropCancel?: boolean;
    sheet?: boolean;
    fill?: boolean;
    /** The initial focus stays on the dialog itself, not on its first control (a key in the header that must not fire on a stray Enter: start the vacuum). */
    focusBox?: boolean;
  } = $props();

  const id = `dlg-${Math.random().toString(36).slice(2)}`;
  // A click cancels only when it also started on the backdrop: a drag from
  // inside the dialog (selecting text) that ends beside it keeps the edits.
  let downOnBackdrop = false;
  let box = $state<HTMLDivElement>();
  let heading = $state<HTMLHeadingElement>();

  onMount(() => {
    const before = document.activeElement as HTMLElement | null;
    // Links inside titleContent are skipped: the initial focus stays as it was
    // without them (they remain reachable with Tab).
    const first = focusBox ? undefined : [...(box?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? [])].find((el) => !heading?.contains(el));
    (first ?? box)?.focus();
    return () => before?.focus?.();
  });

  const FOCUSABLE = 'input:not([disabled]), select:not([disabled]), textarea:not([disabled]), button:not([disabled]), a[href]';

  // Escape cancels; Tab and Shift+Tab cycle inside the dialog.
  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      oncancel();
      return;
    }
    if (e.key !== 'Tab' || !box) return;
    e.stopPropagation();
    const items = [...box.querySelectorAll<HTMLElement>(FOCUSABLE)];
    if (items.length === 0) {
      e.preventDefault();
      box.focus();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const active = document.activeElement;
    if (e.shiftKey && (active === first || !box.contains(active))) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && (active === last || !box.contains(active))) {
      e.preventDefault();
      first.focus();
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions (Escape is the keyboard way) -->
<div
  class="backdrop"
  onpointerdown={(e) => (downOnBackdrop = e.target === e.currentTarget)}
  onclick={(e) => {
    if (backdropCancel && downOnBackdrop && e.target === e.currentTarget) oncancel();
    downOnBackdrop = false;
  }}
>
  <div class="dialog" class:wide class:xwide class:framed={!!footer} class:sheet class:fill={fill && !!footer} role="dialog" aria-modal="true" aria-labelledby={titleContent ? undefined : id} aria-label={titleContent ? title : undefined} bind:this={box} {onkeydown} tabindex="-1">
    <div class="head">
      <h2 {id} bind:this={heading}>{#if titleContent}{@render titleContent()}{:else}{title}{/if}</h2>
      {#if headActions}<div class="head-actions">{@render headActions()}</div>{/if}
      {#if closable}
        <button type="button" class="close secondary" aria-label={t('common.close')} onclick={oncancel}>
          <span aria-hidden="true">×</span>
        </button>
      {/if}
    </div>
    <div class="body">{@render children()}</div>
    {#if footer}<div class="foot">{@render footer()}</div>{/if}
  </div>
</div>

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    z-index: 50;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 1rem;
    background: rgb(0 0 0 / 0.45);
  }
  .dialog {
    width: min(32rem, 100%);
    background: var(--color-surface-raised);
    color: var(--color-text);
    border-radius: var(--radius-l);
    padding: 1.25rem;
    max-height: calc(100dvh - 2rem);
    overflow-y: auto;
    box-sizing: border-box;
    box-shadow: var(--shadow-2);
  }
  /* With a footer: head and footer stay, the body between them scrolls. */
  .dialog.framed {
    display: flex;
    flex-direction: column;
    padding: 0;
    overflow: hidden;
  }
  .framed .head {
    margin: 0;
    padding: var(--space-4) var(--space-5) var(--space-3);
    border-bottom: 1px solid var(--color-border-subtle);
  }
  .framed .body {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: var(--space-4) var(--space-5);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: var(--space-2);
    padding: var(--space-3) var(--space-5) max(var(--space-3), env(safe-area-inset-bottom));
    border-top: 1px solid var(--color-border-subtle);
    background: var(--color-surface);
  }
  /* Phone: a full-screen sheet. */
  @media (max-width: 600px) {
    .backdrop:has(.framed) {
      padding: 0;
    }
    .dialog.framed {
      width: 100%;
      height: 100dvh;
      max-height: none;
      border-radius: 0;
    }
    .framed .head {
      padding-top: max(var(--space-4), env(safe-area-inset-top));
    }
  }
  /*
   * Phone: every dialog is a full-screen sheet. In a dialog without a footer
   * the trailing button row of the content (.actions) stays at the bottom
   * edge while the content scrolls, so confirming never needs a long scroll.
   */
  @media (max-width: 600px) {
    .backdrop {
      padding: 0;
    }
    .dialog:not(.framed) {
      width: 100%;
      height: 100dvh;
      max-height: none;
      border-radius: 0;
      padding: max(1.25rem, env(safe-area-inset-top)) 1rem 0;
    }
    /* a short dialog still has its button row at the bottom edge */
    .dialog:not(.framed) {
      display: flex;
      flex-direction: column;
    }
    .dialog:not(.framed) .body {
      flex: 1 1 auto;
      display: flex;
      flex-direction: column;
    }
    .dialog:not(.framed) .body > :global(form) {
      flex: 1 1 auto;
      display: flex;
      flex-direction: column;
    }
    .dialog:not(.framed) .body :global(.actions:last-child) {
      position: sticky;
      bottom: 0;
      z-index: 1;
      margin: auto -1rem 0;
      padding: var(--space-3) 1rem max(var(--space-3), env(safe-area-inset-bottom));
      border-top: 1px solid var(--color-border-subtle);
      background: var(--color-surface-raised);
    }
  }
  /* Phone, sheet: from the bottom edge, as high as the content (the dialog scrolls itself beyond 90 %). */
  @media (max-width: 600px) {
    .backdrop:has(.sheet) {
      align-items: flex-end;
    }
    .dialog.sheet:not(.framed) {
      height: auto;
      max-height: 90dvh;
      border-radius: var(--radius-l) var(--radius-l) 0 0;
      padding: 1rem 1rem max(1.25rem, env(safe-area-inset-bottom));
      overscroll-behavior: contain;
      animation: sheet-up 0.2s ease-out;
    }
  }
  @keyframes sheet-up {
    from {
      transform: translateY(2rem);
      opacity: 0;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .dialog.sheet {
      animation: none;
    }
  }
  .framed.fill .body {
    display: flex;
    flex-direction: column;
    overflow: hidden;
    padding: 0;
  }
  @media (min-width: 601px) {
    .dialog.fill {
      height: min(48rem, calc(100dvh - 2rem));
    }
  }
  .dialog.wide {
    width: min(36rem, 100%);
  }
  .dialog.xwide {
    width: min(60rem, 100%);
  }
  /* Form fields fill the body and may shrink: a long option text never makes
     the content wider than the dialog (no sideways scrolling). Controls
     outside a .field or fieldset (details overlay) keep their own sizing. */
  .body :global(:is(.field, fieldset) :is(input:not([type='checkbox'], [type='radio'], [type='color']), select, textarea)) {
    width: 100%;
    min-width: 0;
    box-sizing: border-box;
  }
  .body :global(:is(fieldset, .field, form > *)) {
    min-width: 0;
  }
  /* Phone: a labelled field beside a button (.row) takes the row; the button wraps below. */
  @media (max-width: 600px) {
    .body :global(.row > .field) {
      flex: 1 1 12rem;
    }
  }
  .head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0 0 0.75rem;
  }
  h2 {
    margin: 0;
    font-size: 1.15rem;
  }
  .head-actions {
    flex: none;
    margin-inline-start: auto;
    display: flex;
    align-items: center;
    min-height: 1.75rem;
  }
  .close {
    flex: none;
    width: 2.75rem;
    height: 2.75rem;
    margin: -0.5rem -0.5rem 0 0;
    padding: 0;
    font-size: var(--font-size-xl);
    line-height: 1;
  }
</style>
