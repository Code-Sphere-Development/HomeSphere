<script lang="ts">
  import { mdiCheck, mdiContentSave, mdiPlus, mdiRedo, mdiRestore, mdiUndo } from '@mdi/js';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import Icon from '../Icon.svelte';
  import type { EditorDrafts } from './drafts.svelte';

  /**
   * The edit-mode bar, sticky while the page scrolls: what is edited (form
   * factor switch with own/inherited state, "not saved" marker), the edit
   * actions (add widget, undo/redo, fit) and the way out (discard, save,
   * done). All state comes from `drafts`; the actions are the editor's.
   * On a phone the bar takes two compact rows and the labels of secondary
   * buttons shrink to icons.
   */
  let {
    drafts,
    template,
    onselect,
    oncreateown,
    onremoveown,
    onadd,
    onfit,
    ondiscard,
    onsave,
    onclose
  }: {
    drafts: EditorDrafts;
    template: boolean;
    onselect: (ff: FormFactor) => void;
    oncreateown: () => void;
    onremoveown: () => void;
    onadd: () => void;
    onfit: (fit: boolean) => void;
    ondiscard: () => void;
    onsave: () => void;
    onclose: () => void;
  } = $props();

  const FFS: FormFactor[] = ['phone', 'tablet', 'desktop'];
  const busy = $derived(drafts.loading || drafts.saving);
  const status = $derived(
    !drafts.loaded
      ? ''
      : !drafts.editable && drafts.inheritedFrom
        ? t('editor.inherits_from', { from: t(`editor.ff.${drafts.inheritedFrom}`) })
        : t('editor.own_layout')
  );
</script>

<div class="toolbar" class:dirty={drafts.anyDirty} role="toolbar" aria-label={t('editor.toolbar')}>
  {#if !template}
    <div class="row top">
      <div class="seg" role="group" aria-label={t('editor.form_factor')}>
        {#each FFS as ff (ff)}
          {@const name = t(`editor.ff.${ff}`)}
          <button
            type="button"
            class="seg-btn"
            aria-pressed={drafts.ff === ff}
            aria-label={drafts.dirty(ff) ? t('editor.ff_unsaved', { ff: name }) : name}
            onclick={() => onselect(ff)}
            >{name}{#if drafts.dirty(ff)}<span class="dot" aria-hidden="true">•</span>{/if}</button
          >
        {/each}
      </div>
      <span class="status" aria-live="polite">{status}</span>
      {#if drafts.anyDirty}<span class="pill" role="status">{t('editor.unsaved_short')}</span>{/if}

      <div class="group more">
        {#if drafts.loaded && !drafts.editable}
          <button type="button" class="primary" disabled={busy} onclick={oncreateown}>{t('editor.create_own')}</button>
        {:else if drafts.loaded && drafts.ff !== 'desktop'}
          <button type="button" class="quiet" disabled={busy} onclick={onremoveown}>{t('editor.remove_own')}</button>
        {/if}
        {#if drafts.editable}
          <label class="fit">
            <input type="checkbox" checked={drafts.layout?.fit ?? false} onchange={(e) => onfit(e.currentTarget.checked)} />
            <span>{t('editor.fit')}</span>
          </label>
        {/if}
      </div>
    </div>
  {/if}

  <div class="row actions">
    {#if !template}
      {#if drafts.editable}
        <button type="button" class="add" disabled={busy} onclick={onadd}
          ><Icon path={mdiPlus} size="1.2em" /> <span>{t('editor.add_widget')}</span></button
        >
      {/if}
      <div class="group">
        <button
          type="button"
          class="quiet icon"
          disabled={!drafts.canUndo}
          aria-label={t('editor.undo')}
          title={t('editor.undo')}
          aria-keyshortcuts="Control+Z Meta+Z"
          onclick={() => drafts.undo()}><Icon path={mdiUndo} size="1.2em" /></button
        >
        <button
          type="button"
          class="quiet icon"
          disabled={!drafts.canRedo}
          aria-label={t('editor.redo')}
          title={t('editor.redo')}
          aria-keyshortcuts="Control+Shift+Z Meta+Shift+Z"
          onclick={() => drafts.redo()}><Icon path={mdiRedo} size="1.2em" /></button
        >
      </div>
      <span class="spacer"></span>
      <button type="button" class="quiet discard" aria-label={t('editor.discard')} title={t('editor.discard')} disabled={!drafts.anyDirty || busy} onclick={ondiscard}
        ><Icon path={mdiRestore} size="1.2em" /> <span class="lbl">{t('editor.discard')}</span></button
      >
      <button type="button" class="save" disabled={!drafts.anyDirty || busy} onclick={onsave}
        ><Icon path={mdiContentSave} size="1.2em" /> <span>{t('editor.save')}</span></button
      >
    {:else}
      <span class="spacer"></span>
    {/if}
    <button type="button" class="done" aria-label={t('editor.done')} onclick={onclose}><Icon path={mdiCheck} size="1.2em" /> <span>{t('editor.done')}</span></button>
  </div>
</div>

<style>
  .toolbar {
    position: sticky;
    top: var(--space-2);
    z-index: 5;
    display: grid;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    margin-bottom: var(--space-3);
    background: color-mix(in srgb, var(--color-surface-raised) 92%, transparent);
    backdrop-filter: blur(10px);
    border-radius: var(--radius-l);
    box-shadow: 0 0 0 1px var(--color-border), var(--shadow-2);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
  }
  .top {
    padding-bottom: var(--space-2);
    border-bottom: 1px solid var(--color-border-subtle, var(--color-border));
  }
  .group {
    display: flex;
    align-items: center;
    gap: 2px;
  }
  .more {
    margin-inline-start: auto;
    gap: var(--space-3);
  }
  .spacer {
    flex: 1;
  }
  /* Form factor switch: one segmented control. */
  .seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--radius-m);
    background: var(--color-surface-sunken);
  }
  .seg-btn {
    background: transparent;
    border: 0;
    box-shadow: none;
    color: var(--color-text-muted);
    padding: var(--space-1) var(--space-3);
    min-height: 2.25rem;
    border-radius: calc(var(--radius-m) - 2px);
  }
  .seg-btn[aria-pressed='true'] {
    background: var(--color-surface-raised);
    color: var(--color-text);
    font-weight: 600;
    box-shadow: var(--shadow-1);
  }
  .dot {
    margin-left: 0.25em;
    color: var(--color-warn);
  }
  .status {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  .pill {
    padding: 2px 10px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--color-warn) 18%, transparent);
    color: var(--color-warn);
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  .fit {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  button {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
  }
  .quiet {
    background: transparent;
    border-color: transparent;
    box-shadow: none;
    color: var(--color-text);
  }
  .quiet:hover:not(:disabled) {
    background: var(--color-accent-soft);
  }
  .icon {
    padding: var(--space-2);
    min-width: 2.5rem;
    justify-content: center;
  }
  .add {
    background: var(--color-accent-soft);
    color: var(--color-text);
    border-color: transparent;
    font-weight: 600;
  }
  .save {
    font-weight: 600;
  }
  .done {
    background: var(--color-surface-sunken);
    color: var(--color-text);
    border-color: transparent;
    font-weight: 600;
  }
  .dirty .done {
    background: transparent;
    border-color: var(--color-border);
  }
  /* Phone: two compact rows; secondary labels shrink to icons. */
  @media (max-width: 640px) {
    /* The info card scrolls away; only the action bar stays on screen (it sticks to the page, not to the toolbar). */
    .toolbar {
      display: contents;
    }
    .top {
      border-bottom: 0;
      padding: var(--space-2);
      margin-bottom: var(--space-3);
      border-radius: var(--radius-l);
      background: var(--color-surface-raised);
      box-shadow: 0 0 0 1px var(--color-border);
    }
    .actions {
      position: sticky;
      top: 0;
      z-index: 5;
      flex-wrap: nowrap;
      padding: var(--space-2);
      margin-bottom: var(--space-3);
      border-radius: var(--radius-l);
      background: color-mix(in srgb, var(--color-surface-raised) 94%, transparent);
      backdrop-filter: blur(10px);
      box-shadow: 0 0 0 1px var(--color-border), var(--shadow-2);
    }
    .seg {
      flex: 1 1 100%;
    }
    .seg-btn {
      flex: 1;
    }
    .more {
      margin-inline-start: 0;
      flex: 1 1 100%;
    }
    .lbl {
      display: none;
    }
    /* "Widget hinzufügen" floats as an action button in the corner, within thumb reach. */
    .add {
      position: fixed;
      right: var(--space-4);
      bottom: calc(var(--space-4) + env(safe-area-inset-bottom));
      z-index: 6;
      padding: var(--space-3) var(--space-4);
      border-radius: 999px;
      background: var(--color-accent);
      color: var(--color-accent-text);
      box-shadow: var(--shadow-2);
    }
    .more {
      justify-content: space-between;
    }
    .actions {
      gap: var(--space-1);
    }
    .done span {
      display: none;
    }
  }
</style>
