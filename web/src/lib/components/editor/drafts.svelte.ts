import { ApiError } from '$lib/api';
import { deleteLayout, loadDashboard, putLayout, putTabs, type Layout, type Tab } from '$lib/dashboards';
import { errorMessage } from '$lib/errors';
import type { FormFactor } from '$lib/formfactor';
import { t } from '$lib/i18n';
import { columns, place, reflow, tabLayout, type LayoutV2, type LayoutV3, type SubWidgetV3, type TabV3 } from '$lib/layout';
import { MAX_TABS, tabIdFor } from './ops';
import { getWidget } from '$lib/widgets/registry';
import { createHistory, type History } from './undo';

/** The editor state of one form factor. */
export interface Draft {
  /** The whole layout as edited: the content of every tab, placed on this grid. */
  history: History<LayoutV3>;
  /** The layout as loaded or last saved (what the server holds; without tabs removed meanwhile). */
  base: LayoutV3;
  /** Revision of the own layout on the server (0: none). */
  revision: number;
  /**
   * Saved tabs removed tabs, so the core pruned the stored layout with a new
   * revision: read it again right before this layout is saved next (kept
   * until that succeeded, so a retry reads it again).
   */
  needsRevision: boolean;
  /** The form factor the shown layout is inherited from (null: own or none at all). */
  inheritedFrom: FormFactor | null;
  /** Whether this form factor is edited as its own layout. */
  own: boolean;
  /** contentKey of the layout as stored on the server; null: an own layout not saved yet. */
  saved: string | null;
  conflict: boolean;
  error: string;
}

export type SaveResult = 'saved' | 'conflict' | 'error' | 'nothing';

/** Save order: the form factors others inherit from first. */
const ORDER: FormFactor[] = ['desktop', 'tablet', 'phone'];

const json = (v: unknown) => JSON.stringify(v);

/**
 * v without what JSON from the core may leave out (empty strings, false,
 * null), with sorted keys: the same content gives the same text whether it
 * was built here or came back from the core.
 */
function canonical(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(canonical);
  if (v && typeof v === 'object') {
    const out: Record<string, unknown> = {};
    for (const k of Object.keys(v).sort()) {
      const x = (v as Record<string, unknown>)[k];
      if (x === undefined || x === null || x === '' || x === false) continue;
      out[k] = canonical(x);
    }
    return out;
  }
  return v;
}

/**
 * What a layout shows, independent of the tab order and of empty tabs (the
 * core lists every tab of the dashboard, in its order): equal keys, equal
 * content. Used for "unsaved changes" and to see whether a stored layout
 * changed.
 */
function contentKey(l: LayoutV3): string {
  const tabs = l.tabs
    .filter((x) => x.subheader.length > 0 || x.sections.length > 0)
    .map((x) => ({ id: x.id, subheader: x.subheader, sections: x.sections }))
    .sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  return json(canonical({ fit: l.fit, tabs }));
}

/** Every tab of l placed on the grid of `cols` (reflowed from `from` columns when inherited). */
function placeTabs(l: LayoutV3, cols: number, from: number | null): LayoutV3 {
  return {
    ...l,
    tabs: l.tabs.map((tab) => {
      const v2 = tabLayout(l.fit, tab.sections);
      return { ...tab, sections: (from !== null ? reflow(v2, from, cols, (type) => getWidget(type)?.spec.sizes) : place(v2, cols)).sections };
    })
  };
}

const emptyTab = (id: string): TabV3 => ({ id, subheader: [], sections: [] });

/** The content of tab `id` (empty when the layout has none for it yet, e.g. a new tab). */
function tabOf(l: LayoutV3, id: string): TabV3 {
  return l.tabs.find((x) => x.id === id) ?? emptyTab(id);
}

/** l with tab `id` changed (added when missing) and the given fit. */
function withTab(l: LayoutV3, id: string, patch: Partial<TabV3>, fit = l.fit): LayoutV3 {
  const has = l.tabs.some((x) => x.id === id);
  const tabs = has ? l.tabs.map((x) => (x.id === id ? { ...x, ...patch } : x)) : [...l.tabs, { ...emptyTab(id), ...patch }];
  return { ...l, fit, tabs };
}

/** l with only the tabs listed in `ids`. */
function onlyTabs(l: LayoutV3, ids: Set<string>): LayoutV3 {
  return l.tabs.every((x) => ids.has(x.id)) ? l : { ...l, tabs: l.tabs.filter((x) => ids.has(x.id)) };
}

/** The layout as sent to the core: one entry per tab of the dashboard, in its order. */
function forSave(l: LayoutV3, tabs: Tab[]): LayoutV3 {
  return { version: 3, fit: l.fit, tabs: tabs.map((x) => tabOf(l, x.id)) };
}

/** Message for a refused save: the layout codes of the core (with its detail), else the general one. */
export function saveErrorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    const key = `editor.errors.${e.code}`;
    const msg = t(key);
    if (msg !== key) return e.message && e.message !== e.code ? `${msg} (${e.message})` : msg;
  }
  return errorMessage(e);
}

/**
 * The layouts being edited, per form factor, kept in memory until saved:
 * switching the form factor keeps unsaved changes. A form factor without own
 * layout shows the inherited one (reflowed onto its grid) read-only until an
 * own layout is created from it. Saving sends each changed layout with the
 * revision it was loaded with; a 409 marks a conflict instead of overwriting.
 *
 * The tabs (id, title, order) belong to the dashboard, not to a form factor:
 * adding, renaming, moving and removing a tab applies to every form factor,
 * one tab is edited at a time (`tabId`), and changed tabs are saved before
 * the layouts (the core drops layout content of tabs it does not know).
 */
export class EditorDrafts {
  ff = $state<FormFactor>('desktop');
  loading = $state(false);
  loadError = $state('');
  saving = $state(false);
  /** The tabs of the dashboard as edited, in their order. */
  tabs = $state<Tab[]>([]);
  /** The tab being edited. */
  tabId = $state('');
  tabsError = $state('');
  // JSON of the tabs as stored; #tabsKnown: taken from the first load (again after discarding).
  #savedTabs = $state('');
  #tabsKnown = false;
  // Drafts hold closures (History), so they live outside $state; #tick makes reads reactive.
  #drafts = new Map<FormFactor, Draft>();
  #tick = $state(0);
  #seq = 0;
  /**
   * Whether anything was stored on the server in this session (tabs or a
   * layout saved or removed), also by a save that stopped at a later form
   * factor: the dashboard view must load again when the editor closes.
   */
  storedAny = false;

  readonly dashboardId: string;
  readonly slug: string;

  /** `tab`: the tab to start with (the one shown; an unknown id: the first). */
  constructor(dashboardId: string, slug: string, tab = '') {
    this.dashboardId = dashboardId;
    this.slug = slug;
    this.tabId = tab;
  }

  #changed() {
    this.#tick++;
  }

  draft(ff: FormFactor = this.ff): Draft | undefined {
    void this.#tick;
    return this.#drafts.get(ff);
  }

  /** The sections (and fit) of the edited tab as the v2 layout the grid engine works on. */
  get layout(): LayoutV2 | undefined {
    const l = this.draft()?.history.current;
    return l ? tabLayout(l.fit, tabOf(l, this.tabId).sections) : undefined;
  }

  /** Every section, widget and chip id of the layout (all tabs): new ids must differ from them. */
  get usedIds(): string[] {
    const l = this.draft()?.history.current;
    return l ? l.tabs.flatMap((x) => [...x.subheader.map((c) => c.id), ...x.sections.flatMap((s) => [s.id, ...s.widgets.map((w) => w.id)])]) : [];
  }

  /** The chips of the edited tab. */
  get subheader(): SubWidgetV3[] {
    const l = this.draft()?.history.current;
    return l ? tabOf(l, this.tabId).subheader : [];
  }

  // Primitive getters for the current form factor: a draft is mutated in
  // place, so reading these (not the draft object) keeps the UI up to date.
  get loaded(): boolean {
    return this.draft() !== undefined;
  }

  get editable(): boolean {
    return this.draft()?.own ?? false;
  }

  get inheritedFrom(): FormFactor | null {
    return this.draft()?.inheritedFrom ?? null;
  }

  get conflict(): boolean {
    return this.draft()?.conflict ?? false;
  }

  get error(): string {
    return this.tabsError || (this.draft()?.error ?? '');
  }

  dirty(ff: FormFactor = this.ff): boolean {
    const d = this.draft(ff);
    return !!d && d.own && d.saved !== contentKey(d.history.current);
  }

  get tabsDirty(): boolean {
    return this.#savedTabs !== '' && json(this.tabs) !== this.#savedTabs;
  }

  get anyDirty(): boolean {
    return this.tabsDirty || ORDER.some((ff) => this.dirty(ff));
  }

  get canUndo(): boolean {
    const d = this.draft();
    return !!d?.own && d.history.canUndo();
  }

  get canRedo(): boolean {
    const d = this.draft();
    return !!d?.own && d.history.canRedo();
  }

  /** Shows a form factor; loads it unless it is already in memory. */
  async select(ff: FormFactor): Promise<void> {
    this.ff = ff;
    if (!this.#drafts.has(ff)) await this.load(ff);
  }

  /** (Re)loads a form factor from the server, dropping its draft. */
  async load(ff: FormFactor): Promise<void> {
    const my = ++this.#seq;
    this.loading = true;
    this.loadError = '';
    try {
      const d = await loadDashboard(this.slug, ff);
      if (my !== this.#seq) return;
      if (!this.#tabsKnown) {
        this.tabs = d.tabs;
        this.#savedTabs = json(d.tabs);
        this.#tabsKnown = true;
      }
      if (!this.tabs.some((x) => x.id === this.tabId)) this.tabId = this.tabs[0]?.id ?? 'main';
      const cols = columns(ff);
      const from = d.inherited_from && d.inherited_from !== ff ? d.inherited_from : null;
      // Tabs removed in this session (not saved yet) are left out here, too.
      const full = onlyTabs(placeTabs(d.layout, cols, from ? columns(from) : null), new Set(this.tabs.map((x) => x.id)));
      this.#drafts.set(ff, {
        history: createHistory(full),
        base: full,
        revision: d.revision,
        needsRevision: false,
        inheritedFrom: from,
        own: !from,
        saved: from ? null : contentKey(full),
        conflict: false,
        error: ''
      });
      this.#changed();
    } catch (e) {
      if (my === this.#seq) this.loadError = errorMessage(e);
    } finally {
      if (my === this.#seq) this.loading = false;
    }
  }

  #push(d: Draft, next: LayoutV3): void {
    d.history.push(next);
    d.error = '';
    this.#changed();
  }

  /** A new state of the edited tab's sections or of fit (one undo step); ignored when not editable or unchanged. */
  apply(next: LayoutV2): void {
    const d = this.draft();
    if (!d?.own) return;
    const cur = d.history.current;
    if (next.fit === cur.fit && json(next.sections) === json(tabOf(cur, this.tabId).sections)) return;
    this.#push(d, withTab(cur, this.tabId, { sections: next.sections }, next.fit));
  }

  /** A new list of chips for the edited tab (one undo step); ignored when not editable or unchanged. */
  applySubheader(next: SubWidgetV3[]): void {
    const d = this.draft();
    if (!d?.own) return;
    const cur = d.history.current;
    if (json(next) === json(tabOf(cur, this.tabId).subheader)) return;
    this.#push(d, withTab(cur, this.tabId, { subheader: next }));
  }

  undo(): void {
    const d = this.draft();
    if (!d?.own) return;
    const before = d.history.current;
    this.#follow(before, d.history.undo());
    this.#changed();
  }

  redo(): void {
    const d = this.draft();
    if (!d?.own) return;
    const before = d.history.current;
    this.#follow(before, d.history.redo());
    this.#changed();
  }

  /** A step undone or redone on another tab than the edited one: that tab is shown (no hidden changes). */
  #follow(before: LayoutV3, after: LayoutV3): void {
    const key = (l: LayoutV3, id: string) => json(l.tabs.find((x) => x.id === id) ?? null);
    if (key(before, this.tabId) !== key(after, this.tabId)) return;
    const changed = this.tabs.find((x) => key(before, x.id) !== key(after, x.id));
    if (changed) this.tabId = changed.id;
  }

  // --- tabs (shared by every form factor) ----------------------------------

  selectTab(id: string): void {
    if (this.tabs.some((x) => x.id === id)) this.tabId = id;
  }

  /**
   * Adds a tab titled `title` after the others and edits it; its id comes
   * from the title. A tab without a title (the implicit one) is named
   * first: with two tabs both show in the tab bar. null: no title, or the
   * dashboard has the most tabs allowed. The id is not one of a tab
   * removed but not saved yet: the stored layouts still hold its content.
   */
  addTab(title: string, untitled: string): string | null {
    const name = title.trim();
    if (!name || this.tabs.length >= MAX_TABS) return null;
    const stored: Tab[] = this.#savedTabs ? JSON.parse(this.#savedTabs) : [];
    const id = tabIdFor(name, [...this.tabs, ...stored].map((x) => x.id));
    this.tabs = [...this.tabs.map((x) => (x.title ? x : { ...x, title: untitled })), { id, title: name, icon: '' }];
    this.tabId = id;
    return id;
  }

  renameTab(id: string, title: string): void {
    const name = title.trim();
    if (name) this.tabs = this.tabs.map((x) => (x.id === id ? { ...x, title: name } : x));
  }

  /** Moves a tab one place left (delta -1) or right (+1); unchanged at either end. */
  moveTab(id: string, delta: number): void {
    const i = this.tabs.findIndex((x) => x.id === id);
    const j = i + delta;
    if (i < 0 || j < 0 || j >= this.tabs.length) return;
    const tabs = [...this.tabs];
    [tabs[i], tabs[j]] = [tabs[j], tabs[i]];
    this.tabs = tabs;
  }

  /**
   * Removes a tab and its content from the draft of every form factor
   * (the steps to undo included; the core removes it from the stored
   * layouts when the tabs are saved). The last tab stays.
   */
  removeTab(id: string): void {
    const i = this.tabs.findIndex((x) => x.id === id);
    if (i < 0 || this.tabs.length <= 1) return;
    this.tabs = this.tabs.filter((x) => x.id !== id);
    const keep = new Set(this.tabs.map((x) => x.id));
    const drop = (l: LayoutV3) => onlyTabs(l, keep);
    for (const d of this.#drafts.values()) {
      d.history.map(drop);
      d.base = drop(d.base);
      if (d.saved !== null) d.saved = contentKey(d.base);
    }
    if (this.tabId === id) this.tabId = this.tabs[Math.max(0, i - 1)].id;
    this.#changed();
  }

  // --- own layouts ---------------------------------------------------------

  /** Makes the inherited layout (already reflowed onto this grid) the own one of this form factor; saved with the rest. */
  createOwn(): void {
    const d = this.draft();
    if (!d || d.own) return;
    d.own = true;
    d.inheritedFrom = null;
    d.saved = null;
    d.history.reset(d.history.current);
    this.#changed();
  }

  /** Removes the own layout of the current form factor (on the server if stored), so it inherits again. */
  async removeOwn(): Promise<void> {
    const ff = this.ff;
    const d = this.draft(ff);
    if (!d?.own) return;
    if (d.revision > 0) {
      try {
        await deleteLayout(this.dashboardId, ff);
        this.storedAny = true;
      } catch (e) {
        d.error = errorMessage(e);
        this.#changed();
        return;
      }
    }
    this.#forgetInherited();
    await this.load(ff);
  }

  /** Drops every unsaved change (tabs included) and loads the current form factor again. */
  async discard(): Promise<void> {
    this.#drafts.clear();
    this.#tabsKnown = false;
    this.tabsError = '';
    this.#changed();
    await this.load(this.ff);
  }

  /**
   * Saves changed tabs, then every changed form factor. Stops at the first
   * refusal and shows that form factor: 'conflict' (someone saved in
   * between; nothing is overwritten) or 'error' (refused, message shown).
   */
  async save(): Promise<SaveResult> {
    const tabsChanged = this.tabsDirty;
    const todo = ORDER.filter((ff) => this.dirty(ff));
    if (!tabsChanged && todo.length === 0) return 'nothing';
    this.saving = true;
    try {
      if (tabsChanged) {
        const r = await this.#saveTabs();
        if (r) return r;
      }
      for (const ff of todo) {
        const d = this.#drafts.get(ff)!;
        if (d.needsRevision) {
          const r = await this.#refreshRevision(ff, d);
          if (r) return r;
        }
        const current = d.history.current;
        try {
          d.revision = await putLayout(this.dashboardId, ff, d.revision, forSave(current, this.tabs) as Layout);
          this.storedAny = true;
          d.base = current;
          d.saved = contentKey(current);
          d.conflict = false;
          d.error = '';
        } catch (e) {
          if (e instanceof ApiError && (e.status === 409 || e.code === 'layout_conflict')) d.conflict = true;
          else d.error = saveErrorMessage(e);
          this.ff = ff;
          return d.conflict ? 'conflict' : 'error';
        } finally {
          this.#changed();
        }
      }
      this.#forgetInherited();
      if (!this.#drafts.has(this.ff)) await this.load(this.ff);
      return 'saved';
    } finally {
      this.saving = false;
    }
  }

  /**
   * Stores the tabs. When tabs were removed, the core took their content
   * out of its stored layouts with a new revision each: every own stored
   * layout reads its revision again before it is saved next. null: go on.
   */
  async #saveTabs(): Promise<SaveResult | null> {
    const before: Tab[] = JSON.parse(this.#savedTabs);
    try {
      const stored = await putTabs(this.dashboardId, this.tabs.map((x) => ({ id: x.id, title: x.title, icon: x.icon })));
      this.storedAny = true;
      this.tabs = stored;
      this.#savedTabs = json(stored);
      this.tabsError = '';
    } catch (e) {
      this.tabsError = saveErrorMessage(e);
      return 'error';
    }
    const kept = new Set(this.tabs.map((x) => x.id));
    if (before.some((x) => !kept.has(x.id))) {
      for (const d of this.#drafts.values()) if (d.own && d.revision > 0) d.needsRevision = true;
    }
    return null;
  }

  /**
   * Reads the revision the pruning gave the stored layout of ff. It is
   * taken when the stored content is what this draft started from (minus
   * the removed tabs); anything more was saved by someone else meanwhile:
   * a conflict, nothing is overwritten. null: go on.
   */
  async #refreshRevision(ff: FormFactor, d: Draft): Promise<SaveResult | null> {
    try {
      const r = await loadDashboard(this.slug, ff);
      const now = r.inherited_from && r.inherited_from !== ff ? null : placeTabs(r.layout, columns(ff), null);
      if (!now || contentKey(now) !== contentKey(d.base)) {
        d.conflict = true;
        this.ff = ff;
        return 'conflict';
      }
      d.revision = r.revision;
      d.needsRevision = false;
      return null;
    } catch (e) {
      d.error = errorMessage(e);
      this.ff = ff;
      return 'error';
    } finally {
      this.#changed();
    }
  }

  /** Inherited previews may be stale once another form factor changed; they load again when shown. */
  #forgetInherited() {
    for (const [ff, d] of this.#drafts) if (!d.own) this.#drafts.delete(ff);
    this.#changed();
  }
}
