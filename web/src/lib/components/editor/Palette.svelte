<script lang="ts">
  import { SvelteMap } from 'svelte/reactivity';
  import type { FormFactor } from '$lib/formfactor';
  import { iconPath } from '$lib/icons';
  import { locale, t } from '$lib/i18n';
  import { getWidget } from '$lib/widgets/registry';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
  import { defaultSize } from './ops';
  import { CATEGORIES, categoryCounts, inCategory, searchPalette, type Category, type PaletteEntry } from './palette';

  /**
   * "Add widget": a gallery of cards over devices, capabilities, groups,
   * areas and widget types (cards sorted by name), filtered by a search and
   * by category. Each card shows an illustrative preview (the widget's icon
   * in a frame as big as its default size on the grid) with its size, and the
   * widget type suggested for a capability; other fitting types can be
   * chosen instead. "Info hinzufügen" (the subheader) uses it with the info
   * entries and without a target section (chips have no size).
   */
  let {
    entries,
    sections,
    sectionId = '',
    title = t('editor.palette.title'),
    searchHint = t('editor.palette.search_hint'),
    formFactor = 'desktop',
    cols = 12,
    onadd,
    oncancel
  }: {
    entries: PaletteEntry[];
    /** The sections to add to; absent: no choice of section (the subheader). */
    sections?: { id: string; title: string }[];
    /** Preselected target section ("" : a new section is created). */
    sectionId?: string;
    title?: string;
    searchHint?: string;
    /** The form factor and grid being edited: the default sizes shown are those of it. */
    formFactor?: FormFactor;
    cols?: number;
    onadd: (entry: PaletteEntry, type: string, sectionId: string) => void;
    oncancel: () => void;
  } = $props();

  const MAX = 100;
  let query = $state('');
  let category = $state<Category | null>(null);
  // svelte-ignore state_referenced_locally
  let target = $state(sectionId);
  const chosen = new SvelteMap<string, string>();
  const searched = $derived(searchPalette(entries, query));
  const counts = $derived(categoryCounts(searched));
  const categories = $derived(CATEGORIES.filter((c) => counts.has(c)));
  // A category that has no match any more (after a search) shows everything.
  const active = $derived(category !== null && counts.has(category) ? category : null);
  const found = $derived(inCategory(searched, active));
  const shown = $derived(found.slice(0, MAX));

  const typeTitle = (type: string) => getWidget(type)?.spec.title[$locale] ?? type;

  /** Footprint of a type on the grid, for the card's frame and size text. */
  function footprint(type: string) {
    const spec = getWidget(type)?.spec;
    if (!spec) return null;
    const size = defaultSize(spec, formFactor, cols);
    return { spec, size, chip: spec.zone === 'subheader' };
  }
</script>

<Dialog {title} {oncancel} xwide closable>
  <div class="controls">
    <label class="field grow">
      <span>{t('editor.palette.search')}</span>
      <input type="search" bind:value={query} placeholder={searchHint} autocomplete="off" />
    </label>
    {#if sections}
      <label class="field">
        <span>{t('editor.palette.section')}</span>
        <select bind:value={target}>
          {#each sections as s (s.id)}
            <option value={s.id}>{s.title || t('editor.section_untitled')}</option>
          {/each}
          {#if sections.length === 0}<option value="">{t('editor.palette.new_section')}</option>{/if}
        </select>
      </label>
    {/if}
  </div>

  <div class="layout">
    <div class="cats" role="group" aria-label={t('editor.palette.categories')}>
      <button type="button" class="cat" aria-pressed={active === null} onclick={() => (category = null)}>
        {t('editor.palette.tab_all')} <span class="count">{searched.length}</span>
      </button>
      {#each categories as c (c)}
        <button type="button" class="cat" aria-pressed={active === c} onclick={() => (category = c)}>
          {t(`editor.palette.cat.${c}`)} <span class="count">{counts.get(c)}</span>
        </button>
      {/each}
    </div>

    <div class="gallery">
      {#if shown.length === 0}
        <p class="meta">{t('editor.palette.none')}</p>
      {:else}
        <ul class="cards">
          {#each shown as e (e.key)}
            {@const type = chosen.get(e.key) ?? e.suggested}
            {@const fp = footprint(type)}
            <li class="card">
              <div class="preview" aria-hidden="true">
                {#if fp}
                  <span
                    class="shape"
                    class:chip={fp.chip}
                    style:width={fp.chip ? undefined : `${Math.min(100, Math.max(24, (fp.size.w / cols) * 100))}%`}
                    style:height={fp.chip ? undefined : `${Math.min(100, Math.max(34, (fp.size.h / 6) * 100))}%`}
                    title={t('editor.palette.preview', { w: fp.size.w, h: fp.size.h })}
                  >
                    <Icon path={iconPath(fp.spec.icon)} size="1.5em" />
                  </span>
                {/if}
              </div>
              <div class="what">
                <span class="label" title={e.label}>{e.label}</span>
                <span class="meta">{e.kind === 'widget' ? t(`editor.palette.cat.${e.category}`) : e.detail}</span>
                {#if fp && !fp.chip}
                  <span class="meta size"
                    >{fp.spec.sizes.max.w === fp.spec.sizes.min.w && fp.spec.sizes.max.h === fp.spec.sizes.min.h
                      ? t('editor.palette.size', { w: fp.size.w, h: fp.size.h })
                      : t('editor.palette.size_range', { w: fp.size.w, h: fp.size.h, mw: fp.spec.sizes.max.w, mh: fp.spec.sizes.max.h })}</span
                  >
                {/if}
              </div>
              {#if e.types.length > 1}
                <select
                  aria-label={t('editor.palette.type_for', { name: e.label })}
                  value={type}
                  onchange={(ev) => chosen.set(e.key, ev.currentTarget.value)}
                >
                  {#each e.types as ty (ty)}
                    <option value={ty}>{ty === e.suggested ? t('editor.palette.suggested', { title: typeTitle(ty) }) : typeTitle(ty)}</option>
                  {/each}
                </select>
              {:else if e.kind !== 'widget'}
                <span class="meta type">{typeTitle(type)}</span>
              {/if}
              <button
                type="button"
                class="secondary add"
                aria-label={t('editor.palette.add_named', { name: e.label })}
                onclick={() => onadd(e, type, target)}>{t('editor.palette.add')}</button
              >
            </li>
          {/each}
        </ul>
        {#if found.length > MAX}<p class="meta">{t('editor.palette.more', { count: found.length - MAX })}</p>{/if}
      {/if}
    </div>
  </div>

  {#snippet footer()}
    <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
  {/snippet}
</Dialog>

<style>
  .controls {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin-bottom: var(--space-3);
  }
  .field {
    display: grid;
    gap: var(--space-1);
    flex: 1 1 10rem;
    font-size: var(--font-size-s);
  }
  .field.grow {
    flex: 3 1 16rem;
  }
  .layout {
    display: grid;
    grid-template-columns: 11rem minmax(0, 1fr);
    gap: var(--space-4);
    align-items: start;
  }
  .cats {
    display: flex;
    flex-direction: column;
    gap: 2px;
    position: sticky;
    top: 0;
  }
  .cat {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: var(--space-2);
    text-align: left;
    background: transparent;
    border-color: transparent;
    box-shadow: none;
    color: var(--color-text-muted);
  }
  .cat[aria-pressed='true'] {
    background: var(--color-accent-soft);
    color: var(--color-text);
    font-weight: 600;
  }
  .count {
    font-size: var(--font-size-s);
    opacity: 0.75;
  }
  .gallery {
    min-height: 16rem;
  }
  .cards {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(11rem, 1fr));
    gap: var(--space-3);
  }
  .card {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    padding: var(--space-3);
    border-radius: var(--radius-l);
    background: var(--color-surface);
    box-shadow: 0 0 0 1px var(--color-border);
    min-width: 0;
  }
  .card:hover {
    box-shadow: 0 0 0 2px var(--color-accent);
  }
  /* A mini grid: the frame is the (12 × 6 cells) canvas, the shape the widget's default size on it. */
  .preview {
    display: flex;
    align-items: flex-start;
    justify-content: flex-start;
    height: 4.5rem;
    padding: 4px;
    border-radius: var(--radius-m);
    background:
      linear-gradient(var(--color-border) 1px, transparent 1px) 0 0 / 100% 25%,
      linear-gradient(90deg, var(--color-border) 1px, transparent 1px) 0 0 / 8.333% 100%,
      var(--color-surface-sunken);
  }
  .shape {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--radius-s);
    background: var(--color-accent);
    color: var(--color-accent-text);
    box-shadow: var(--shadow-1);
  }
  .shape.chip {
    width: auto;
    height: 1.9rem;
    padding: 0 var(--space-3);
    border-radius: 999px;
    align-self: center;
    margin-inline: auto;
  }
  .what {
    flex: 1;
    display: grid;
    align-content: start;
    min-width: 0;
  }
  .label {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .what .meta {
    margin: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .what .size {
    font-variant-numeric: tabular-nums;
    white-space: normal;
  }
  .type {
    margin: 0;
  }
  .add {
    width: 100%;
  }
  /* Phone: the categories become a row of chips above the cards. */
  @media (max-width: 600px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
    .cats {
      flex-direction: row;
      overflow-x: auto;
      position: static;
      padding-bottom: var(--space-1);
    }
    .cat {
      flex: none;
      border-color: var(--color-border);
    }
    .cards {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: var(--space-2);
    }
  }
</style>
