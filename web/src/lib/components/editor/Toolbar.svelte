<script lang="ts">
  import { mdiPlus, mdiRedo, mdiUndo } from '@mdi/js';
  import type { FormFactor } from '$lib/formfactor';
  import { t } from '$lib/i18n';
  import Icon from '../Icon.svelte';
  import type { EditorDrafts } from './drafts.svelte';

  /**
   * The edit-mode bar: form factor switch (with own/inherited state), own
   * layout actions, undo/redo, discard, save and done. All state comes from
   * `drafts`; the actions are the editor's.
   */
  let {
    drafts,
    template,
    exportHref = '',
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
    /** The template export of the saved desktop layout ("" = none). */
    exportHref?: string;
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

<div class="toolbar" role="toolbar" aria-label={t('editor.toolbar')}>
  {#if !template}
    <div class="group" role="group" aria-label={t('editor.form_factor')}>
      {#each FFS as ff (ff)}
        {@const name = t(`editor.ff.${ff}`)}
        <button
          type="button"
          class="secondary seg"
          aria-pressed={drafts.ff === ff}
          aria-label={drafts.dirty(ff) ? t('editor.ff_unsaved', { ff: name }) : name}
          onclick={() => onselect(ff)}
          >{name}{#if drafts.dirty(ff)}<span class="dot" aria-hidden="true">•</span>{/if}</button
        >
      {/each}
    </div>
    <span class="status" aria-live="polite">{status}{#if drafts.anyDirty} · {t('editor.unsaved')}{/if}</span>

    <div class="group">
      {#if drafts.loaded && !drafts.editable}
        <button type="button" disabled={busy} onclick={oncreateown}>{t('editor.create_own')}</button>
      {:else if drafts.loaded && drafts.ff !== 'desktop'}
        <button type="button" class="secondary" disabled={busy} onclick={onremoveown}>{t('editor.remove_own')}</button>
      {/if}
      {#if drafts.editable}
        <button type="button" class="secondary" disabled={busy} onclick={onadd}
          ><Icon path={mdiPlus} size="1.1em" /> {t('editor.add_widget')}</button
        >
        <label class="fit">
          <input type="checkbox" checked={drafts.layout?.fit ?? false} onchange={(e) => onfit(e.currentTarget.checked)} />
          <span>{t('editor.fit')}</span>
        </label>
      {/if}
    </div>

    <div class="group">
      <button
        type="button"
        class="secondary icon"
        disabled={!drafts.canUndo}
        aria-label={t('editor.undo')}
        title={t('editor.undo')}
        aria-keyshortcuts="Control+Z Meta+Z"
        onclick={() => drafts.undo()}><Icon path={mdiUndo} size="1.1em" /></button
      >
      <button
        type="button"
        class="secondary icon"
        disabled={!drafts.canRedo}
        aria-label={t('editor.redo')}
        title={t('editor.redo')}
        aria-keyshortcuts="Control+Shift+Z Meta+Shift+Z"
        onclick={() => drafts.redo()}><Icon path={mdiRedo} size="1.1em" /></button
      >
      <button type="button" class="secondary" disabled={!drafts.anyDirty || busy} onclick={ondiscard}>{t('editor.discard')}</button>
      <button type="button" disabled={!drafts.anyDirty || busy} onclick={onsave}>{t('editor.save')}</button>
    </div>
    {#if exportHref}
      <a class="export" href={exportHref} download title={t('market.template.export_hint')}>{t('market.template.export')}</a>
    {/if}
  {/if}
  <button type="button" class="secondary done" onclick={onclose}>{t('editor.done')}</button>
</div>

<style>
  .toolbar {
    position: sticky;
    top: 0;
    z-index: 5;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
    padding: var(--space-2) var(--space-3);
    margin-bottom: var(--space-3);
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-l);
    box-shadow: var(--shadow-1);
  }
  .group {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
  }
  .seg[aria-pressed='true'] {
    background: var(--color-accent);
    color: var(--color-accent-text);
    border-color: var(--color-accent);
  }
  .dot {
    margin-left: 0.25em;
  }
  .status {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  .icon {
    display: inline-flex;
    align-items: center;
    padding: var(--space-2);
  }
  .fit {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    font-size: var(--font-size-s);
  }
  .done {
    margin-left: auto;
  }
  .export {
    font-size: var(--font-size-s);
    font-weight: 600;
  }
</style>
