<script lang="ts" module>
  export interface WidgetSettingsChange {
    type: string;
    sectionId: string;
    /** Only when the form was submitted (a type without settings has none). */
    config?: Record<string, unknown>;
  }
</script>

<script lang="ts">
  import { analyze, type Choice, type Choices } from '$lib/admin/schema';
  import { taskLists } from '$lib/tasks';
  import { locale, t } from '$lib/i18n';
  import type { WidgetV2 } from '$lib/layout';
  import type { WidgetSpec } from '$lib/widgets/contract';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import Dialog from '../Dialog.svelte';
  import SchemaForm from '../admin/SchemaForm.svelte';
  import type { Broken } from './ops';

  /**
   * The settings of a widget, in a modal over the dashboard: its type
   * (among the types that fit what it is bound to), its section and the
   * form built from the type's config schema (the admin SchemaForm). The
   * changes stay in the dialog until "Übernehmen" hands them over as one
   * edit; "Abbrechen", Escape or a click beside the dialog drop them. A
   * form with errors keeps what was typed.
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
    onapply,
    onremove,
    oncancel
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
    onapply: (change: WidgetSettingsChange) => void;
    onremove: () => void;
    oncancel: () => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  let type = $state(widget.type);
  // svelte-ignore state_referenced_locally
  let section = $state(sectionId);

  // The form follows the chosen type; a new type starts with its own (empty) settings.
  const currentSpec = $derived(type === widget.type ? spec : typeChoices.find((c) => c.spec.type === type)?.spec);
  // A schema naming the task lists ("format": "task-list") offers those
  // the viewer sees; the form waits for them.
  const needsTaskLists = $derived(JSON.stringify(currentSpec?.configSchema ?? {}).includes('"format":"task-list"'));
  let taskListChoices = $state<Choice[] | null>(null);
  $effect(() => {
    if (!needsTaskLists) return;
    return taskLists.subscribe((s) => {
      if (s.data) taskListChoices = s.data.map((l) => ({ value: l.id, label: l.name }));
      else if (s.status !== 'loading') taskListChoices = [];
    });
  });
  const choices = $derived<Choices>(taskListChoices ? { 'task-list': taskListChoices } : {});
  const fields = $derived(currentSpec?.configSchema ? analyze(currentSpec.configSchema, {}, choices) : null);
  const hasForm = $derived(!!currentSpec && !!fields && fields.length > 0);
  const formId = `wset-${Math.random().toString(36).slice(2)}`;
</script>

<Dialog title={t('editor.settings_of', { title })} {oncancel} wide closable backdropCancel>
  <div class="settings">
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
        <select value={type} onchange={(e) => (type = e.currentTarget.value)}>
          {#each typeChoices as c (c.spec.type)}
            <option value={c.spec.type}>{c.spec.title[$locale]}</option>
          {/each}
        </select>
      </label>
    {/if}

    {#if sections.length > 1}
      <label class="field">
        <span>{t('editor.config.section')}</span>
        <select value={section} onchange={(e) => (section = e.currentTarget.value)}>
          {#each sections as s (s.id)}
            <option value={s.id}>{s.title || t('editor.section_untitled')}</option>
          {/each}
        </select>
      </label>
    {/if}

    {#if hasForm && currentSpec && needsTaskLists && taskListChoices === null}
      <p class="meta" role="status">{t('common.loading')}</p>
    {:else if hasForm && currentSpec}
      {#key type}
        <SchemaForm
          schema={currentSpec.configSchema}
          value={type === widget.type ? (widget.config ?? {}) : {}}
          {choices}
          {formId}
          onsubmit={(v) => onapply({ type, sectionId: section, config: (v ?? {}) as Record<string, unknown> })}
        />
      {/key}
    {:else if currentSpec}
      <p class="meta">{t('editor.config.none')}</p>
    {/if}
  </div>

  {#snippet footer()}
    <button type="button" class="danger remove" onclick={onremove}>{t('editor.config.remove')}</button>
    <button type="button" class="secondary act" onclick={oncancel}>{t('common.cancel')}</button>
    {#if hasForm}
      <button type="submit" class="act" form={formId}>{t('editor.config.apply')}</button>
    {:else}
      <button type="button" class="act" onclick={() => onapply({ type, sectionId: section })}>{t('editor.config.apply')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .settings {
    display: grid;
    gap: var(--space-3);
  }
  .settings p {
    margin: 0;
  }
  .remove {
    margin-inline-end: auto;
  }
  /* Phone: removing on its own row, cancel and apply side by side below. */
  @media (max-width: 600px) {
    .remove {
      flex: 1 0 100%;
      margin: 0;
    }
    .act {
      flex: 1 1 0;
    }
  }
</style>
