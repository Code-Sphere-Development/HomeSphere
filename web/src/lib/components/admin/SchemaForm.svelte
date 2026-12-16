<script lang="ts">
  import { analyze, build, draftOf, draftRows, MASK, validate, type Choices, type Draft, type Translations } from '$lib/admin/schema';
  import { t } from '$lib/i18n';
  import { ICON_NAMES, iconPath, normalizeIcon } from '$lib/icons';
  import { PALETTE, paletteVar } from '$lib/palette';
  import Icon from '../Icon.svelte';

  /**
   * A form for a plugin's JSON Schema. Supported: string, number, integer,
   * boolean, enum, format uri and password, required, minimum/maximum.
   * Everything else is shown read-only and sent back unchanged. Texts that
   * come from the schema are rendered as text only.
   */
  let {
    schema,
    value,
    onsubmit,
    submitLabel,
    busy = false,
    formId,
    translations = {},
    choices = {}
  }: {
    schema: unknown;
    value: unknown;
    onsubmit: (value: unknown) => void;
    submitLabel?: string;
    busy?: boolean;
    /** Submitted from outside (a dialog's footer button with form={formId}): no button of its own. */
    formId?: string;
    /** The plugin's texts per language, for titles and enum options. */
    translations?: Translations;
    /** Dynamic choice sets by format name (see $lib/admin/schema Choices). */
    choices?: Choices;
  } = $props();

  const uid = `sf-${Math.random().toString(36).slice(2)}`;
  // svelte-ignore state_referenced_locally
  const fields = analyze(schema, translations, choices);
  // svelte-ignore state_referenced_locally
  let draft = $state<Draft>(fields ? draftOf(fields, value) : {});
  let submitted = $state(false);
  const errors = $derived(submitted && fields ? validate(fields, draft) : {});

  function submit(e: Event) {
    e.preventDefault();
    submitted = true;
    if (!fields || Object.keys(validate(fields, draft)).length > 0) return;
    onsubmit(build(fields, draft, value));
  }

  /** A secret still showing the mask is cleared before the first keystroke applies. */
  function clearMask(name: string, input: HTMLInputElement) {
    if (draft[name] === MASK) {
      draft[name] = '';
      input.value = '';
    }
  }

  const textMap = (name: string) => (draft[name] ?? {}) as Record<string, string>;
  function setEntry(name: string, id: string, v: string) {
    draft[name] = { ...textMap(name), [id]: v };
  }
  /** Ordered pick list: the picked ids in their order, move one by one place. */
  function move(name: string, ticked: string[], i: number, by: -1 | 1) {
    const next = [...ticked];
    const j = i + by;
    if (j < 0 || j >= next.length) return;
    [next[i], next[j]] = [next[j], next[i]];
    draft[name] = next.join('\n');
  }

  /** Rows editor (arrays of flat objects): the draft holds them as JSON text; empty rows stay while editing. */
  function rowsOfDraft(name: string): Record<string, string>[] {
    try {
      const v = JSON.parse(String(draft[name] ?? '[]')) as unknown;
      return Array.isArray(v) ? (v as Record<string, string>[]) : [];
    } catch {
      return [];
    }
  }
  const setRows = (name: string, rows: Record<string, string>[]) => (draft[name] = JSON.stringify(rows));
  function setCell(name: string, i: number, col: string, v: string) {
    const rows = rowsOfDraft(name);
    rows[i] = { ...rows[i], [col]: v };
    setRows(name, rows);
  }

  const json = (v: unknown) => JSON.stringify(v ?? null, null, 2);
  const stored = (name: string) => (value && typeof value === 'object' ? (value as Record<string, unknown>)[name] : undefined);
</script>

{#if !fields}
  <p class="warn" role="note">{t('admin.schema.unsupported')}</p>
  <textarea readonly rows="8" aria-label={t('admin.schema.json')}>{json(value)}</textarea>
{:else}
  <form id={formId} onsubmit={submit} novalidate>
    {#each fields as f, i (f.name)}
      {@const id = `${uid}-${f.name}`}
      {#if f.group && f.group !== fields[i - 1]?.group}<h4 class="group">{t(`editor.config_group.${f.group}`)}</h4>{/if}
      <div class="field" class:req={f.required}>
        {#if f.kind === 'unsupported'}
          <label for={id}>{f.title}</label>
          <textarea {id} readonly rows="3">{json(stored(f.name))}</textarea>
          <p class="warn" role="note">{t('admin.schema.unsupported')}</p>
        {:else if f.kind === 'boolean'}
          <label class="inline" for={id}>
            <input {id} type="checkbox" bind:checked={draft[f.name] as boolean} />
            <span>{f.title}</span>
          </label>
        {:else if f.kind === 'enum'}
          <label for={id}>{f.title}</label>
          <select
            {id}
            value={draft[f.name] as string}
            onchange={(e) => (draft[f.name] = e.currentTarget.value)}
            aria-invalid={errors[f.name] ? 'true' : undefined}>
            {#if !f.required}<option value="">{f.emptyLabel ?? ''}</option>{/if}
            {#each f.enumValues as e, i (e)}<option value={String(e)}>{f.enumLabels[i]}</option>{/each}
          </select>
        {:else if f.kind === 'password'}
          <label for={id}>{f.title}</label>
          <input
            {id}
            type="password"
            autocomplete="new-password"
            bind:value={draft[f.name] as string}
            onbeforeinput={(e) => clearMask(f.name, e.currentTarget)}
            aria-invalid={errors[f.name] ? 'true' : undefined}
          />
        {:else if f.kind === 'icon'}
          <label for={id}>{f.title}</label>
          <span class="iconrow">
            <input {id} type="text" list="{id}-names" autocomplete="off" placeholder="mdi:…" bind:value={draft[f.name] as string} aria-invalid={errors[f.name] ? 'true' : undefined} />
            {#if normalizeIcon(String(draft[f.name] ?? ''))}<Icon path={iconPath(normalizeIcon(String(draft[f.name] ?? '')))} />{/if}
          </span>
          <datalist id="{id}-names">{#each ICON_NAMES as n (n)}<option value={n}></option>{/each}</datalist>
        {:else if f.kind === 'rows'}
          {@const rows = rowsOfDraft(f.name)}
          <fieldset class="rows" {id}>
            <legend>{f.title}</legend>
            {#each rows as row, i (i)}
              <div class="row">
                {#each f.columns ?? [] as c (c.name)}
                  {#if c.enumValues.length > 0}
                    <select aria-label={`${c.title} ${i + 1}`} value={row[c.name] ?? ''} onchange={(e) => setCell(f.name, i, c.name, e.currentTarget.value)}>
                      <option value="">{c.title}</option>
                      {#each c.enumValues as v, k (v)}<option value={v}>{c.enumLabels[k]}</option>{/each}
                    </select>
                  {:else}
                    <input type="text" autocomplete="off" placeholder={c.title} aria-label={`${c.title} ${i + 1}`} maxlength={c.maxLength} value={row[c.name] ?? ''} oninput={(e) => setCell(f.name, i, c.name, e.currentTarget.value)} />
                  {/if}
                {/each}
                <button type="button" class="secondary mv" aria-label={t('editor.config.remove_row', { n: i + 1 })} onclick={() => setRows(f.name, rows.filter((_, k) => k !== i))}>×</button>
              </div>
            {/each}
            <button type="button" class="secondary add" disabled={f.maxItems !== undefined && rows.length >= f.maxItems} onclick={() => setRows(f.name, [...rows, {}])}>{t('editor.config.add_row')}</button>
          </fieldset>
        {:else if f.kind === 'map'}
          <fieldset class="entries" {id}>
            <legend>{f.title}</legend>
            {#if (f.options ?? []).length === 0}
              <span class="meta">{t('editor.config.entries_none')}</span>
            {/if}
            {#each f.options ?? [] as o (o.value)}
              {@const cur = textMap(f.name)[o.value] ?? ''}
              <label class="entry">
                <span class="entry-name">{o.label}</span>
                {#if f.mapKind === 'color'}
                  <span class="iconrow">
                    <select value={cur} aria-label={o.label} onchange={(e) => setEntry(f.name, o.value, e.currentTarget.value)}>
                      <option value="">{t('editor.config.color_none')}</option>
                      {#each PALETTE as c (c)}<option value={c}>{t(`editor.config.colors.${c}`)}</option>{/each}
                    </select>
                    {#if paletteVar(cur)}<span class="swatch" style:background={paletteVar(cur)} aria-hidden="true"></span>{/if}
                  </span>
                {:else if f.mapKind === 'icon'}
                  <span class="iconrow">
                    <input type="text" list="{id}-names" autocomplete="off" placeholder="mdi:…" value={cur} oninput={(e) => setEntry(f.name, o.value, e.currentTarget.value)} />
                    {#if normalizeIcon(cur)}<Icon path={iconPath(normalizeIcon(cur))} />{/if}
                  </span>
                {:else}
                  <input type="text" autocomplete="off" placeholder={o.label} maxlength={f.maxLength} value={cur} oninput={(e) => setEntry(f.name, o.value, e.currentTarget.value)} />
                {/if}
              </label>
            {/each}
            {#if f.mapKind === 'icon'}<datalist id="{id}-names">{#each ICON_NAMES as n (n)}<option value={n}></option>{/each}</datalist>{/if}
          </fieldset>
        {:else if f.kind === 'array' && f.options && f.ordered}
          {@const ticked = String(draft[f.name] ?? '').split('\n').filter(Boolean)}
          {@const label = (v: string) => f.options!.find((c) => c.value === v)?.label ?? v}
          <fieldset class="ticks" {id}>
            <legend>{f.title}</legend>
            {#each ticked as v, i (v)}
              <span class="picked">
                <span class="entry-name">{i + 1}. {label(v)}</span>
                <button type="button" class="secondary mv" disabled={i === 0} aria-label={t('editor.config.move_up', { name: label(v) })} onclick={() => move(f.name, ticked, i, -1)}>↑</button>
                <button type="button" class="secondary mv" disabled={i === ticked.length - 1} aria-label={t('editor.config.move_down', { name: label(v) })} onclick={() => move(f.name, ticked, i, 1)}>↓</button>
                <button type="button" class="secondary mv" aria-label={t('editor.config.remove_entry', { name: label(v) })} onclick={() => (draft[f.name] = ticked.filter((x) => x !== v).join('\n'))}>×</button>
              </span>
            {/each}
            <select
              aria-label={t('editor.config.add_entry')}
              value=""
              onchange={(e) => {
                const v = e.currentTarget.value;
                if (v) draft[f.name] = [...ticked, v].join('\n');
                e.currentTarget.value = '';
              }}>
              <option value="">{t('editor.config.add_entry')}</option>
              {#each f.options.filter((o) => !ticked.includes(o.value)) as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
            </select>
          </fieldset>
        {:else if f.kind === 'array' && f.options}
          {@const ticked = String(draft[f.name] ?? '').split('\n').filter(Boolean)}
          <fieldset class="ticks" {id}>
            <legend>{f.title}</legend>
            {#each f.options as o (o.value)}
              <label class="inline">
                <input
                  type="checkbox"
                  checked={ticked.includes(o.value)}
                  onchange={(e) => {
                    // In the order of the choices; values not among them (not the editor's to see) stay.
                    const on = e.currentTarget.checked;
                    const known = f.options!.map((c) => c.value);
                    const next = known.filter((v) => (v === o.value ? on : ticked.includes(v)));
                    draft[f.name] = [...next, ...ticked.filter((v) => !known.includes(v))].join('\n');
                  }}
                />
                <span>{o.label}</span>
              </label>
            {/each}
          </fieldset>
        {:else if f.kind === 'array'}
          <label for={id}>{f.title}</label>
          <textarea {id} rows="4" bind:value={draft[f.name] as string} aria-invalid={errors[f.name] ? 'true' : undefined}></textarea>
          <span class="meta">{t('admin.schema.one_per_line')}</span>
        {:else}
          <label for={id}>{f.title}</label>
          <input
            {id}
            type="text"
            inputmode={f.kind === 'uri' ? 'url' : f.kind === 'string' ? 'text' : 'decimal'}
            autocomplete="off"
            bind:value={draft[f.name] as string}
            aria-invalid={errors[f.name] ? 'true' : undefined}
          />
        {/if}
        {#if f.description}<span class="meta">{f.description}</span>{/if}
        {#if errors[f.name]}<span class="error" role="alert">{errors[f.name]}</span>{/if}
      </div>
    {/each}
    {#if !formId}
      <div class="actions">
        <button type="submit" disabled={busy}>{submitLabel ?? t('common.save')}</button>
      </div>
    {/if}
  </form>
{/if}

<style>
  .ticks {
    display: grid;
    gap: var(--space-1);
    border: 0;
    padding: 0;
    margin: 0;
  }
  .ticks legend {
    padding: 0;
    margin-block-end: var(--space-1);
  }
  .group {
    margin: var(--space-3) 0 0;
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .entries {
    display: grid;
    gap: var(--space-2);
    border: 0;
    padding: 0;
    margin: 0;
  }
  .entries legend {
    padding: 0;
    margin-block-end: var(--space-1);
  }
  .entry {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    align-items: center;
    gap: var(--space-2);
  }
  .entry-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .iconrow {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .iconrow input {
    flex: 1;
    min-width: 0;
  }
  .rows {
    display: grid;
    gap: var(--space-2);
    border: 0;
    padding: 0;
    margin: 0;
  }
  .rows legend {
    padding: 0;
    margin-block-end: var(--space-1);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .row > input,
  .row > select {
    flex: 1 1 8rem;
    min-width: 0;
  }
  .add {
    justify-self: start;
  }
  .swatch {
    flex: none;
    width: 1.25rem;
    height: 1.25rem;
    border-radius: 50%;
  }
  .picked {
    display: flex;
    align-items: center;
    gap: var(--space-1);
  }
  .picked .entry-name {
    flex: 1;
    min-width: 0;
  }
  .mv {
    padding: 0 var(--space-2);
  }
  .field {
    display: grid;
    gap: 0.25rem;
    font-size: 0.9rem;
  }
  .req > label:not(.inline)::after {
    content: ' *';
  }
  label.inline {
    display: flex;
    align-items: center;
    gap: 0.6rem;
  }
  textarea {
    font-family: ui-monospace, monospace;
    font-size: 0.85rem;
    width: 100%;
    box-sizing: border-box;
  }
  .warn {
    color: var(--color-warn);
    margin: 0;
    font-size: 0.85rem;
  }
</style>
