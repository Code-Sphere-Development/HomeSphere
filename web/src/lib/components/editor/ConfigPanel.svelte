<script lang="ts">
  import { mdiClose } from '@mdi/js';
  import { analyze } from '$lib/admin/schema';
  import { locale, t } from '$lib/i18n';
  import type { WidgetV2 } from '$lib/layout';
  import type { WidgetSpec } from '$lib/widgets/contract';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import Icon from '../Icon.svelte';
  import SchemaForm from '../admin/SchemaForm.svelte';
  import type { Broken } from './ops';

  /**
   * Side panel with the settings of the selected widget: its type (among the
   * types that fit what it is bound to), its section and the form built from
   * the widget type's config schema (the admin SchemaForm).
   */
  let {
    widget,
    spec,
    title,
    target,
    broken,
    typeChoices,
    sections,
    sectionId,
    onchangetype,
    onsection,
    onconfig,
    onremove,
    onclose
  }: {
    widget: WidgetV2;
    spec: WidgetSpec | undefined;
    title: string;
    /** What the widget is bound to, as text ("" : nothing). */
    target: string;
    broken: Broken | null;
    typeChoices: RegisteredWidget[];
    sections: { id: string; title: string }[];
    sectionId: string;
    onchangetype: (type: string) => void;
    onsection: (sectionId: string) => void;
    onconfig: (config: Record<string, unknown>) => void;
    onremove: () => void;
    onclose: () => void;
  } = $props();

  const headingId = `cfg-${Math.random().toString(36).slice(2)}`;
  const fields = $derived(spec?.configSchema ? analyze(spec.configSchema) : null);
</script>

<aside class="panel card" aria-labelledby={headingId}>
  <header>
    <h2 id={headingId}>{t('editor.settings_of', { title })}</h2>
    <button type="button" class="secondary close" aria-label={t('common.close')} onclick={onclose}><Icon path={mdiClose} size="1.1em" /></button>
  </header>

  {#if broken === 'loading'}
    <p class="meta" role="status">{t('editor.broken.loading', { type: widget.type })}</p>
  {:else if broken}
    <p class="error" role="note">
      {broken === 'unknown_type' ? t('editor.broken.unknown_type', { type: widget.type }) : t('editor.broken.unknown_ref')}
      {t('editor.broken.hint')}
    </p>
  {/if}

  {#if target}
    <p class="meta">{t('editor.config.target')}: {target}</p>
  {/if}

  {#if spec && typeChoices.length > 1}
    <label class="field">
      <span>{t('editor.config.type')}</span>
      <select value={widget.type} onchange={(e) => onchangetype(e.currentTarget.value)}>
        {#each typeChoices as c (c.spec.type)}
          <option value={c.spec.type}>{c.spec.title[$locale]}</option>
        {/each}
      </select>
    </label>
  {/if}

  {#if sections.length > 1}
    <label class="field">
      <span>{t('editor.config.section')}</span>
      <select value={sectionId} onchange={(e) => onsection(e.currentTarget.value)}>
        {#each sections as s (s.id)}
          <option value={s.id}>{s.title || t('editor.section_untitled')}</option>
        {/each}
      </select>
    </label>
  {/if}

  {#if spec && fields && fields.length > 0}
    {#key `${widget.id}:${widget.type}`}
      <SchemaForm
        schema={spec.configSchema}
        value={widget.config ?? {}}
        submitLabel={t('editor.config.apply')}
        onsubmit={(v) => onconfig((v ?? {}) as Record<string, unknown>)}
      />
    {/key}
  {:else if spec}
    <p class="meta">{t('editor.config.none')}</p>
  {/if}

  <div class="actions">
    <button type="button" class="danger" onclick={onremove}>{t('editor.config.remove')}</button>
  </div>
</aside>

<style>
  .panel {
    display: grid;
    gap: var(--space-3);
    align-content: start;
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  h2 {
    margin: 0;
    font-size: var(--font-size-m);
  }
  .close {
    display: inline-flex;
    padding: var(--space-1);
  }
  .field {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
  }
</style>
