<script lang="ts" module>
  export interface WidgetSettingsChange {
    type: string;
    sectionId: string;
    /** Only when the form was submitted (a type without settings has none). */
    config?: Record<string, unknown>;
    /** Only when a room could be chosen ("" : none). */
    areaId?: string;
    /** Grid widgets: the visibility condition (null: none). */
    visibleIf?: VisibleIf | null;
  }
</script>

<script lang="ts">
  import { analyze, usesEntryMaps, usesFormat, type Choice, type Choices } from '$lib/admin/schema';
  import { taskLists } from '$lib/tasks';
  import { byName } from '$lib/calendar/format';
  import { loadDevices, type Device } from '$lib/devices';
  import { DEVICE_FORMATS, deviceChoices } from '$lib/widgets/choices';
  import { entriesFor } from '$lib/widgets/display';
  import { calendarList } from '$lib/calendar/store.svelte';
  import { locale, t } from '$lib/i18n';
  import type { WidgetSpec } from '$lib/widgets/contract';
  import type { RegisteredWidget } from '$lib/widgets/registry';
  import { iconPath } from '$lib/icons';
  import { parseValue, visibleIfOf, VISIBLE_OPS, type VisibleIf } from '$lib/visibility';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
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
    widget: { type: string; config?: unknown; area_id?: string; w?: number; h?: number; visible_if?: unknown };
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
  // Visibility (grid widgets only): shown while a capability's value compares true.
  const visSupported = $derived(widget.w !== undefined && spec?.zone !== 'subheader');
  // svelte-ignore state_referenced_locally
  const startCond = visibleIfOf(widget);
  // svelte-ignore state_referenced_locally
  let visOn = $state(!!startCond);
  // svelte-ignore state_referenced_locally
  let visCap = $state(startCond?.capability_id ?? '');
  // svelte-ignore state_referenced_locally
  let visOp = $state<VisibleIf['op']>(startCond?.op ?? 'eq');
  // svelte-ignore state_referenced_locally
  let visValue = $state(startCond ? String(startCond.value) : '');
  const visNumeric = $derived(visOp === 'gt' || visOp === 'lt');
  const visValueBad = $derived(visOn && (visValue.trim() === '' || (visNumeric && typeof parseValue(visValue) !== 'number')));
  const visibleIf = $derived<VisibleIf | null>(visOn && visCap && !visValueBad ? { capability_id: visCap, op: visOp, value: parseValue(visValue) } : null);
  const extra = $derived({ ...(areas ? { areaId: area } : {}), ...(visSupported ? { visibleIf } : {}) });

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
  // The entries a list widget shows (for per-entry names and icons) come from the same devices.
  const needsEntries = $derived(usesEntryMaps(currentSpec?.configSchema));
  const formNeedsDevices = $derived(needsEntries || DEVICE_FORMATS.some((f) => usesFormat(currentSpec?.configSchema, f)));
  const needsDevices = $derived(formNeedsDevices || (visSupported && visOn));
  let deviceChoiceSets = $state<Choices | null>(null);
  let loadedDevices = $state<Device[]>([]);
  $effect(() => {
    if (!needsDevices || deviceChoiceSets) return;
    let live = true;
    loadDevices().then(
      (d) => live && ((loadedDevices = d), (deviceChoiceSets = deviceChoices(d))),
      () => live && (deviceChoiceSets = deviceChoices([]))
    );
    return () => (live = false);
  });
  const choices = $derived<Choices>({
    ...(deviceChoiceSets ?? {}),
    ...(needsEntries && currentSpec ? { entry: entriesFor(currentSpec.type, loadedDevices, (type === widget.type ? (widget.config ?? {}) : {}) as Record<string, unknown>) } : {}),
    ...(taskListChoices ? { 'task-list': taskListChoices } : {}),
    ...(calendarChoices ? { calendar: calendarChoices } : {})
  });
  const capChoices = $derived(deviceChoiceSets?.capability ?? []);
  const waiting = $derived((needsTaskLists && taskListChoices === null) || (needsCalendars && calendarChoices === null) || (formNeedsDevices && deviceChoiceSets === null));
  const fields = $derived(currentSpec?.configSchema ? analyze(currentSpec.configSchema, {}, choices) : null);
  const hasForm = $derived(!!currentSpec && !!fields && fields.length > 0);
  const sizeNote = $derived(
    spec && widget.w !== undefined && widget.h !== undefined && spec.zone !== 'subheader'
      ? t('editor.config_size', { w: widget.w, h: widget.h, minw: spec.sizes.min.w, minh: spec.sizes.min.h, maxw: spec.sizes.max.w, maxh: spec.sizes.max.h })
      : ''
  );
  const showGeneral = $derived((!!spec && typeChoices.length > 1) || sections.length > 1 || !!areas);
  const formId = `wset-${Math.random().toString(36).slice(2)}`;
</script>

<Dialog title={t('editor.settings_of', { title })} {oncancel} wide closable backdropCancel>
  <div class="settings">
    <div class="id">
      <span class="badge"><Icon path={iconPath((currentSpec ?? spec)?.icon)} size="1.4em" /></span>
      <div class="id-text">
        <strong>{(currentSpec ?? spec)?.title[$locale] ?? widget.type}</strong>
        {#if target}<span class="meta">{t('editor.config.target')}: {target}</span>{/if}
      </div>
    </div>
    {#if broken === 'loading'}
      <p class="meta" role="status">{t('editor.broken.loading', { type: widget.type })}</p>
    {:else if broken}
      <p class="error" role="note">
        {broken === 'unknown_type' ? t('editor.broken.unknown_type', { type: widget.type }) : t('editor.broken.unknown_ref')}
        {t('editor.broken.hint')}
      </p>
    {/if}

    {#if showGeneral}<h3 class="group-title">{t('editor.config_group.general')}</h3>{/if}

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

    {#if hasForm}<h3 class="group-title">{t('editor.config_group.widget')}</h3>{/if}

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

    {#if visSupported}
      <h3 class="group-title">{t('editor.visibility.title')}</h3>
      <label class="inline">
        <input type="checkbox" bind:checked={visOn} />
        <span>{t('editor.visibility.enable')}</span>
      </label>
      {#if visOn}
        <div class="vis">
          <label class="field">
            <span>{t('editor.visibility.capability')}</span>
            <select value={visCap} onchange={(e) => (visCap = e.currentTarget.value)}>
              {#if !capChoices.some((c) => c.value === visCap)}<option value={visCap}>{visCap || t('editor.visibility.choose')}</option>{/if}
              {#each capChoices as c (c.value)}<option value={c.value}>{c.label}</option>{/each}
            </select>
          </label>
          <div class="vis-cmp">
            <label class="field">
              <span>{t('editor.visibility.op')}</span>
              <select value={visOp} onchange={(e) => (visOp = e.currentTarget.value as VisibleIf['op'])}>
                {#each VISIBLE_OPS as o (o)}<option value={o}>{t(`editor.visibility.ops.${o}`)}</option>{/each}
              </select>
            </label>
            <label class="field">
              <span>{t('editor.visibility.value')}</span>
              <input type="text" autocomplete="off" bind:value={visValue} aria-invalid={visValueBad ? 'true' : undefined} />
            </label>
          </div>
          <p class="meta">{t('editor.visibility.hint')}</p>
          {#if visValueBad}<p class="error" role="alert">{visNumeric ? t('editor.visibility.need_number') : t('editor.visibility.need_value')}</p>{/if}
        </div>
      {/if}
    {/if}

    {#if sizeNote}
      <h3 class="group-title">{t('editor.config_group.size')}</h3>
      <p class="meta size-note">{sizeNote}</p>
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
  .id {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding-bottom: var(--space-3);
    border-bottom: 1px solid var(--color-border-subtle);
  }
  .badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 2.5rem;
    height: 2.5rem;
    border-radius: var(--radius-m);
    background: var(--color-accent-soft);
    color: var(--color-text);
    flex: none;
  }
  .id-text {
    display: grid;
    min-width: 0;
  }
  .id-text .meta {
    margin: 0;
  }
  /* Grouped fields: a small caps heading per group (general, widget, size). */
  .group-title {
    margin: var(--space-2) 0 calc(var(--space-1) * -1);
    font-size: var(--font-size-s);
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .vis {
    display: grid;
    gap: var(--space-3);
  }
  .vis-cmp {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: var(--space-2);
  }
  .field {
    display: grid;
    gap: 0.25rem;
    font-size: 0.9rem;
  }
  label.inline {
    display: flex;
    align-items: center;
    gap: 0.6rem;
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
