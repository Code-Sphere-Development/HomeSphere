<script lang="ts">
  import { tick } from 'svelte';
  import { ApiError } from '$lib/api';
  import {
    BACKGROUND_PRESETS,
    DEFAULT_BACKGROUND_DIM,
    backgroundFileProblem,
    deleteBackground,
    patchDashboard,
    uploadBackground,
    type BackgroundPreset,
    type Dashboard,
    type DashboardPatch
  } from '$lib/dashboards';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { reloadNavigation } from '$lib/stores/app';
  import Dialog from '../Dialog.svelte';

  /**
   * The settings of an own dashboard, opened from the editor: title, icons,
   * sidebar flag and background. Address (slug) and access stay under
   * Verwaltung. Saving is one PATCH; the sidebar is reloaded afterwards
   * (a dashboard change emits no access_changed).
   *
   * The image is stored at once when it is picked or removed (the core keeps
   * one file per dashboard and switches the background to it), so onclose
   * reports a change after an upload or removal even when cancelled.
   */
  let { dashboard, onclose }: { dashboard: Dashboard; onclose: (changed: boolean) => void } = $props();

  type Choice = 'none' | 'image' | `preset:${BackgroundPreset}`;

  // svelte-ignore state_referenced_locally
  const start = dashboard;
  let title = $state(start.title);
  let icon = $state(start.icon);
  let navIcon = $state(start.nav_icon ?? '');
  let sidebar = $state(start.show_in_sidebar);
  const bg = start.background;
  let choice = $state<Choice>(bg?.kind === 'preset' ? `preset:${bg.preset}` : bg?.kind === 'image' && bg.url ? 'image' : 'none');
  let dim = $state(bg?.kind === 'image' ? bg.dim : DEFAULT_BACKGROUND_DIM);
  // The url of the stored image, if known (an image kept behind a preset is not announced by the core).
  let imageUrl = $state<string | null>(bg?.kind === 'image' && bg.url ? bg.url : null);
  let changed = false;
  let busy = $state(false);
  let error = $state('');
  let fileInput = $state<HTMLInputElement>();

  const name = `bg-${Math.random().toString(36).slice(2)}`;

  async function choose(next: Choice) {
    error = '';
    if (next === 'image' && !imageUrl) {
      // No image yet: the radio stays where it was until one is uploaded.
      const prev = choice;
      choice = next;
      await tick();
      choice = prev;
      fileInput?.click();
      return;
    }
    choice = next;
  }

  function uploadError(e: unknown): string {
    if (e instanceof ApiError && e.status === 413) return t('editor.settings.too_large');
    if (e instanceof ApiError && e.status === 415) return t('editor.settings.bad_type');
    return errorMessage(e);
  }

  async function picked(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    error = '';
    const problem = backgroundFileProblem(file);
    if (problem) {
      error = t(problem);
      input.value = '';
      return;
    }
    busy = true;
    try {
      const d = await uploadBackground(start.id, file);
      changed = true;
      const b = d.background;
      imageUrl = b?.kind === 'image' && b.url ? b.url : null;
      if (imageUrl) {
        choice = 'image';
        if (b?.kind === 'image') dim = b.dim;
      }
    } catch (err) {
      error = uploadError(err);
    } finally {
      busy = false;
      input.value = '';
    }
  }

  async function removeImage() {
    error = '';
    busy = true;
    try {
      await deleteBackground(start.id);
      changed = true;
      imageUrl = null;
      if (choice === 'image') choice = 'none';
    } catch (err) {
      error = errorMessage(err);
    } finally {
      busy = false;
    }
  }

  function backgroundField(): DashboardPatch['background'] {
    if (choice === 'image') return { kind: 'image', dim };
    if (choice.startsWith('preset:')) return { kind: 'preset', preset: choice.slice(7) as BackgroundPreset };
    return { kind: 'none' };
  }

  async function save(e: Event) {
    e.preventDefault();
    error = '';
    busy = true;
    try {
      await patchDashboard(start.id, {
        title: title.trim(),
        icon: icon.trim(),
        nav_icon: navIcon.trim(),
        show_in_sidebar: sidebar,
        background: backgroundField()
      });
    } catch (err) {
      error = errorMessage(err);
      busy = false;
      return;
    }
    // A failure only leaves the sidebar stale until the next reload.
    await reloadNavigation().catch(() => {});
    busy = false;
    onclose(true);
  }

  const cancel = () => onclose(changed);
</script>

<Dialog title={t('editor.settings.title')} oncancel={cancel} wide>
  <form onsubmit={save}>
    <label class="field"><span>{t('admin.dashboards.name')}</span><input bind:value={title} required maxlength="200" /></label>
    <label class="field"><span>{t('admin.dashboards.icon')}</span><input bind:value={icon} autocomplete="off" /></label>
    <label class="field"><span>{t('admin.dashboards.nav_icon')}</span><input bind:value={navIcon} autocomplete="off" /></label>
    <label class="field inline"><input type="checkbox" bind:checked={sidebar} /> {t('admin.dashboards.sidebar')}</label>

    <fieldset class="backgrounds">
      <legend>{t('editor.settings.background')}</legend>
      <div class="swatches">
        <label class="swatch">
          <input type="radio" {name} value="none" checked={choice === 'none'} onchange={() => choose('none')} />
          <span class="preview none" aria-hidden="true"></span>
          <span class="label">{t('editor.settings.none')}</span>
        </label>
        {#each BACKGROUND_PRESETS as p (p)}
          <label class="swatch">
            <input type="radio" {name} value="preset:{p}" checked={choice === `preset:${p}`} onchange={() => choose(`preset:${p}`)} />
            <span class="preview" style="background: var(--dash-bg-{p})" aria-hidden="true"></span>
            <span class="label">{t(`editor.settings.preset.${p}`)}</span>
          </label>
        {/each}
        <label class="swatch">
          <input type="radio" {name} value="image" checked={choice === 'image'} onchange={() => choose('image')} />
          <span class="preview image" class:empty={!imageUrl} style:background-image={imageUrl ? `url("${imageUrl}")` : undefined} aria-hidden="true"></span>
          <span class="label">{t('editor.settings.image')}</span>
        </label>
      </div>

      <div class="image-row">
        {#if imageUrl}<img class="image-preview" src={imageUrl} alt={t('editor.settings.image')} />{/if}
        <div class="image-actions">
          <button type="button" class="secondary" disabled={busy} onclick={() => fileInput?.click()}>
            {imageUrl ? t('editor.settings.replace') : t('editor.settings.upload')}
          </button>
          {#if imageUrl}
            <button type="button" class="secondary" disabled={busy} onclick={removeImage}>{t('editor.settings.remove')}</button>
          {/if}
        </div>
        <input class="file" type="file" accept="image/jpeg,image/png,image/webp" bind:this={fileInput} onchange={picked} tabindex="-1" aria-hidden="true" />
      </div>

      {#if choice === 'image'}
        <label class="field dim">
          <span>{t('editor.settings.dim')} <output>{t('editor.settings.dim_value', { value: dim })}</output></span>
          <input type="range" min="0" max="80" step="10" bind:value={dim} aria-label={t('editor.settings.dim')} />
        </label>
      {/if}
    </fieldset>

    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={cancel}>{t('common.cancel')}</button>
      <button type="submit" disabled={busy}>{t('common.save')}</button>
    </div>
  </form>
</Dialog>

<style>
  .backgrounds {
    border: 0;
    margin: var(--space-3) 0 0;
    padding: 0;
    display: grid;
    gap: var(--space-3);
  }
  legend {
    padding: 0;
    margin-bottom: var(--space-2);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .swatches {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(4.75rem, 1fr));
    gap: var(--space-2);
  }
  .swatch {
    position: relative;
    min-width: 0;
    display: grid;
    /* Rows keep their height: a two-line name next door must not stretch the preview (aspect ratio). */
    align-content: start;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    cursor: pointer;
  }
  /* The radio stays in the tab order and the accessibility tree; the tile shows it. */
  .swatch input {
    position: absolute;
    opacity: 0;
    width: 1px;
    height: 1px;
    margin: 0;
  }
  .preview {
    display: block;
    width: 100%;
    box-sizing: border-box;
    aspect-ratio: 3 / 2;
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border);
    background-color: var(--color-bg);
    background-size: cover;
    background-position: center;
  }
  .preview.none {
    background-image: repeating-linear-gradient(135deg, transparent 0 8px, var(--color-border-subtle) 8px 9px);
  }
  .preview.image.empty {
    background-image: repeating-linear-gradient(45deg, transparent 0 8px, var(--color-border-subtle) 8px 9px);
  }
  .swatch input:checked + .preview {
    outline: 3px solid var(--color-accent);
    outline-offset: 2px;
  }
  .swatch input:focus-visible + .preview {
    box-shadow: 0 0 0 3px var(--color-focus);
  }
  .swatch input:checked ~ .label {
    font-weight: 600;
  }
  .image-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
  }
  .image-preview {
    width: 8rem;
    aspect-ratio: 16 / 10;
    object-fit: cover;
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border);
  }
  .image-actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .file {
    display: none;
  }
  .dim span {
    display: flex;
    justify-content: space-between;
  }
</style>
