<script lang="ts">
  import { analyze, build, draftOf, MASK, validate, type Choices, type Draft, type Translations } from '$lib/admin/schema';
  import { t } from '$lib/i18n';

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

  const json = (v: unknown) => JSON.stringify(v ?? null, null, 2);
  const stored = (name: string) => (value && typeof value === 'object' ? (value as Record<string, unknown>)[name] : undefined);
</script>

{#if !fields}
  <p class="warn" role="note">{t('admin.schema.unsupported')}</p>
  <textarea readonly rows="8" aria-label={t('admin.schema.json')}>{json(value)}</textarea>
{:else}
  <form id={formId} onsubmit={submit} novalidate>
    {#each fields as f (f.name)}
      {@const id = `${uid}-${f.name}`}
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
            {#if !f.required}<option value=""></option>{/if}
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
