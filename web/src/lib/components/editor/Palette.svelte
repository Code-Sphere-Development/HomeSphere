<script lang="ts">
  import { SvelteMap } from 'svelte/reactivity';
  import { locale, t } from '$lib/i18n';
  import { getWidget } from '$lib/widgets/registry';
  import Dialog from '../Dialog.svelte';
  import { searchPalette, type PaletteEntry } from './palette';

  /**
   * "Add widget": one search over devices, capabilities, groups, areas and
   * widget types (entries sorted by name). Each capability comes with the
   * widget type suggested for its display type; other fitting types can be
   * chosen instead. "Info hinzufügen" (the subheader) uses it with the
   * info entries and without a target section.
   */
  let {
    entries,
    sections,
    sectionId = '',
    title = t('editor.palette.title'),
    searchHint = t('editor.palette.search_hint'),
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
    onadd: (entry: PaletteEntry, type: string, sectionId: string) => void;
    oncancel: () => void;
  } = $props();

  const MAX = 100;
  let query = $state('');
  // svelte-ignore state_referenced_locally
  let target = $state(sectionId);
  const chosen = new SvelteMap<string, string>();
  const found = $derived(searchPalette(entries, query));
  const shown = $derived(found.slice(0, MAX));

  const typeTitle = (type: string) => getWidget(type)?.spec.title[$locale] ?? type;
</script>

<Dialog {title} {oncancel} wide closable>
  <div class="controls">
    <label class="field">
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

  {#if shown.length === 0}
    <p class="meta">{t('editor.palette.none')}</p>
  {:else}
    <ul class="results">
      {#each shown as e (e.key)}
        {@const type = chosen.get(e.key) ?? e.suggested}
        <li>
          <div class="what">
            <span class="label">{e.label}</span>
            <span class="meta">{e.detail}</span>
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
            class="secondary"
            aria-label={t('editor.palette.add_named', { name: e.label })}
            onclick={() => onadd(e, type, target)}>{t('editor.palette.add')}</button
          >
        </li>
      {/each}
    </ul>
    {#if found.length > MAX}<p class="meta">{t('editor.palette.more', { count: found.length - MAX })}</p>{/if}
  {/if}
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
    flex: 1 1 14rem;
    font-size: var(--font-size-s);
  }
  .results {
    list-style: none;
    margin: 0;
    padding: 0;
    max-height: 60vh;
    overflow: auto;
  }
  li {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: var(--space-2);
    padding: var(--space-2) 0;
    border-bottom: 1px solid var(--color-border);
  }
  .what {
    flex: 1 1 12rem;
    display: grid;
    min-width: 0;
  }
  .label {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .type {
    margin: 0;
  }
</style>
