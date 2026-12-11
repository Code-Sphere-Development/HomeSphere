<script lang="ts">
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
  import { ICON_NAMES, normalizeIcon } from '$lib/icons';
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
   *
   * Icons are names of the bundled set: "home" is saved as "mdi:home", an
   * unknown name is refused inline (it would show the fallback icon). An
   * unknown icon the dashboard already had is kept as long as it is not
   * changed, so other settings can still be saved.
   */
  let { dashboard, onclose }: { dashboard: Dashboard; onclose: (changed: boolean) => void } = $props();

  type Choice = 'none' | 'image' | `preset:${BackgroundPreset}`;

  // svelte-ignore state_referenced_locally
  const start = dashboard;
  let title = $state(start.title);
  let icon = $state(start.icon);
  let navIcon = $state(start.nav_icon ?? '');
  let sidebar = $state(start.show_in_sidebar);
  let fillGaps = $state(start.fill_gaps !== false);
  const bg = start.background;
  // The url of the stored image, also one kept behind a preset (has_image);
  // older cores announce it only while it is shown.
  const startImage = bg && (bg.has_image || bg.kind === 'image') && bg.url ? bg.url : null;
  let imageUrl = $state<string | null>(startImage);
  let choice = $state<Choice>(bg?.kind === 'preset' ? `preset:${bg.preset}` : bg?.kind === 'image' && startImage ? 'image' : 'none');
  let dim = $state(bg?.kind === 'image' ? bg.dim : DEFAULT_BACKGROUND_DIM);
  let changed = false;
  let busy = $state(false);
  let error = $state('');
  let titleError = $state('');
  let iconError = $state('');
  let navIconError = $state('');
  let fileInput = $state<HTMLInputElement>();

  const uid = Math.random().toString(36).slice(2);
  const name = `bg-${uid}`;

  function choose(next: Choice, e: Event) {
    error = '';
    if (next === 'image' && !imageUrl) {
      // No image yet: the group goes back to the current choice (set on the
      // DOM, as the state does not change) and the file picker opens.
      const input = e.currentTarget as HTMLInputElement;
      const current = input.form?.querySelector<HTMLInputElement>(`input[name="${name}"][value="${choice}"]`);
      input.checked = false;
      if (current) current.checked = true;
      fileInput?.click();
      return;
    }
    choice = next;
  }

  /**
   * The icon to save for a field (the normalised name), or null with the
   * field's error set. empty: what an empty field saves.
   */
  function iconValue(raw: string, before: string, empty: string, setError: (m: string) => void): string | null {
    setError('');
    const n = normalizeIcon(raw);
    if (n === '') return empty;
    if (n !== null) return n;
    if (raw.trim() === before.trim()) return before; // unchanged: kept as it was
    setError(t('editor.settings.unknown_icon'));
    return null;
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
      changed = true; // before the request: cancelling mid-upload must still reload
      const d = await uploadBackground(start.id, file);
      const b = d.background;
      imageUrl = b?.url ?? null;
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
      changed = true;
      await deleteBackground(start.id);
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
    titleError = title.trim() === '' ? t('editor.settings.title_required') : '';
    // An empty dashboard icon is the default one (the core requires an icon).
    const iconOut = iconValue(icon, start.icon, 'mdi:view-dashboard', (m) => (iconError = m));
    const navOut = iconValue(navIcon, start.nav_icon ?? '', '', (m) => (navIconError = m));
    if (titleError || iconOut === null || navOut === null) return;
    busy = true;
    try {
      await patchDashboard(start.id, {
        title: title.trim(),
        icon: iconOut,
        nav_icon: navOut,
        show_in_sidebar: sidebar,
        fill_gaps: fillGaps,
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
  <form id="{uid}-form" onsubmit={save} novalidate>
    <label class="field">
      <span>{t('admin.dashboards.name')}</span>
      <input bind:value={title} required maxlength="200" aria-invalid={titleError ? 'true' : undefined} aria-describedby={titleError ? `${uid}-title-err` : undefined} />
      {#if titleError}<span class="error" id="{uid}-title-err">{titleError}</span>{/if}
    </label>
    <label class="field">
      <span>{t('admin.dashboards.icon')}</span>
      <input bind:value={icon} list="{uid}-icons" autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={iconError ? 'true' : undefined} aria-describedby={iconError ? `${uid}-icon-err` : undefined} />
      {#if iconError}<span class="error" id="{uid}-icon-err">{iconError}</span>{/if}
    </label>
    <label class="field">
      <span>{t('admin.dashboards.nav_icon')}</span>
      <input bind:value={navIcon} list="{uid}-icons" autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={navIconError ? 'true' : undefined} aria-describedby={navIconError ? `${uid}-nav-err` : undefined} />
      {#if navIconError}<span class="error" id="{uid}-nav-err">{navIconError}</span>{/if}
    </label>
    <datalist id="{uid}-icons">
      {#each ICON_NAMES as n (n)}<option value={n}></option>{/each}
    </datalist>
    <label class="field inline"><input type="checkbox" bind:checked={sidebar} /> {t('admin.dashboards.sidebar')}</label>
    <label class="field inline"><input type="checkbox" bind:checked={fillGaps} aria-describedby="{uid}-fill-hint" /> {t('admin.dashboards.fill_gaps')}</label>
    <p class="meta hint" id="{uid}-fill-hint">{t('admin.dashboards.fill_gaps_hint')}</p>

    <fieldset class="backgrounds">
      <legend>{t('editor.settings.background')}</legend>
      <div class="swatches">
        <label class="swatch">
          <input type="radio" {name} value="none" checked={choice === 'none'} onchange={(e) => choose('none', e)} />
          <span class="preview none" aria-hidden="true"></span>
          <span class="label">{t('editor.settings.none')}</span>
        </label>
        {#each BACKGROUND_PRESETS as p (p)}
          <label class="swatch">
            <input type="radio" {name} value="preset:{p}" checked={choice === `preset:${p}`} onchange={(e) => choose(`preset:${p}`, e)} />
            <span class="preview" style="background: var(--dash-bg-{p})" aria-hidden="true"></span>
            <span class="label">{t(`editor.settings.preset.${p}`)}</span>
          </label>
        {/each}
        <label class="swatch">
          <input type="radio" {name} value="image" checked={choice === 'image'} onchange={(e) => choose('image', e)} />
          <span class="preview image" class:empty={!imageUrl} style:background-image={imageUrl ? `url("${imageUrl}")` : undefined} aria-hidden="true"></span>
          <span class="label">{t('editor.settings.image')}</span>
        </label>
      </div>

      <div class="image-row">
        {#if imageUrl}<img class="image-preview" src={imageUrl} alt="" />{/if}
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
  </form>

  <!-- In the footer, Save and Cancel stay visible on a phone while the fields scroll. -->
  {#snippet footer()}
    <button type="button" class="secondary" onclick={cancel}>{t('common.cancel')}</button>
    <button type="submit" form="{uid}-form" disabled={busy}>{t('common.save')}</button>
  {/snippet}
</Dialog>

<style>
  .hint {
    margin: calc(-1 * var(--space-2)) 0 0;
  }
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
