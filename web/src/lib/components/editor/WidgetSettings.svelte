<script lang="ts" module>
  export interface WidgetSettingsChange {
    type: string;
    sectionId: string;
    /** Only when the form was submitted (a type without settings has none). */
    config?: Record<string, unknown>;
    /** Only when a room could be chosen ("" : none). */
    areaId?: string;
  }
</script>

<script lang="ts">
  import { analyze, usesFormat, type Choice, type Choices } from '$lib/admin/schema';
  import { taskLists } from '$lib/tasks';
  import { byName } from '$lib/calendar/format';
  import { loadDevices } from '$lib/devices';
  import { DEVICE_FORMATS, deviceChoices } from '$lib/widgets/choices';
  import { calendarList } from '$lib/calendar/store.svelte';
  import { locale, t } from '$lib/i18n';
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
   * form with errors keeps what was typed. Info chips of the subheader use
   * it too: no section, and for counts and averages an optional room.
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
    areas,
    onapply,
    onremove,
    oncancel
  }: {
    /** A tile of a section or a chip of the subheader. */
    widget: { type: string; config?: unknown; area_id?: string };
    spec: WidgetSpec | undefined;
    title: string;
    /** What the widget is bound to, as text ("" : nothing). */
    target: string;
    broken: Broken | null;
    typeChoices: RegisteredWidget[];
    sections: { id: string; title: string }[];
    sectionId: string;
    /** Rooms to limit the widget to (absent: no choice of room). */
    areas?: { id: string; name: string }[];
    onapply: (change: WidgetSettingsChange) => void;
    onremove: () => void;
    oncancel: () => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  let type = $state(widget.type);
  // svelte-ignore state_referenced_locally
  let section = $state(sectionId);
  // svelte-ignore state_referenced_locally
  let area = $state(widget.area_id ?? '');
  const extra = $derived(areas ? { areaId: area } : {});

  // The form follows the chosen type; a new type starts with its own (empty) settings.
  const currentSpec = $derived(type === widget.type ? spec : typeChoices.find((c) => c.spec.type === type)?.spec);
  // A schema naming the task lists ("format": "task-list") offers those
  // the viewer sees; the form waits for them.
  const needsTaskLists = $derived(usesFormat(currentSpec?.configSchema, 'task-list'));
  let taskListChoices = $state<Choice[] | null>(null);
  $effect(() => {
    if (!needsTaskLists) return;
    return taskLists.subscribe((s) => {
      if (s.data) taskListChoices = s.data.map((l) => ({ value: l.id, label: l.name }));
      else if (s.status !== 'loading') taskListChoices = [];
    });
  });
  // Calendars ("format": "calendar") likewise: those the viewer sees, by name.
  const needsCalendars = $derived(usesFormat(currentSpec?.configSchema, 'calendar'));
  let calendarChoices = $state<Choice[] | null>(null);
  $effect(() => {
    if (!needsCalendars) return;
    return calendarList.subscribe((s) => {
      if (s.data) calendarChoices = byName(s.data).map((c) => ({ value: c.id, label: c.name }));
      else if (s.status !== 'loading') calendarChoices = [];
    });
  });
  // Rooms and device capabilities (formats "area", "weather-capability", "temperature-capability"): from the viewer's own devices.
  const needsDevices = $derived(DEVICE_FORMATS.some((f) => usesFormat(currentSpec?.configSchema, f)));
  let deviceChoiceSets = $state<Choices | null>(null);
  $effect(() => {
    if (!needsDevices || deviceChoiceSets) return;
    let live = true;
    loadDevices().then(
      (d) => live && (deviceChoiceSets = deviceChoices(d)),
      () => live && (deviceChoiceSets = deviceChoices([]))
    );
    return () => (live = false);
  });
  const choices = $derived<Choices>({
    ...(deviceChoiceSets ?? {}),
    ...(taskListChoices ? { 'task-list': taskListChoices } : {}),
    ...(calendarChoices ? { calendar: calendarChoices } : {})
  });
  const waiting = $derived((needsTaskLists && taskListChoices === null) || (needsCalendars && calendarChoices === null) || (needsDevices && deviceChoiceSets === null));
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

    {#if areas}
      <label class="field">
        <span>{t('editor.config.area')}</span>
        <select value={area} onchange={(e) => (area = e.currentTarget.value)}>
          <option value="">{t('editor.config.area_all')}</option>
          {#each areas as a (a.id)}
            <option value={a.id}>{a.name}</option>
          {/each}
        </select>
      </label>
    {/if}

    {#if hasForm && currentSpec && waiting}
      <p class="meta" role="status">{t('common.loading')}</p>
    {:else if hasForm && currentSpec}
      {#key type}
        <SchemaForm
          schema={currentSpec.configSchema}
          value={type === widget.type ? (widget.config ?? {}) : {}}
          {choices}
          {formId}
          onsubmit={(v) => onapply({ type, sectionId: section, config: (v ?? {}) as Record<string, unknown>, ...extra })}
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
      <button type="button" class="act" onclick={() => onapply({ type, sectionId: section, ...extra })}>{t('editor.config.apply')}</button>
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
