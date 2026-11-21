import { ApiError } from '$lib/api';
import { deleteLayout, loadDashboard, putLayout, type Layout } from '$lib/dashboards';
import { errorMessage } from '$lib/errors';
import type { FormFactor } from '$lib/formfactor';
import { t } from '$lib/i18n';
import { columns, place, reflow, type LayoutV2 } from '$lib/layout';
import { createHistory, type History } from './undo';

/** The editor state of one form factor. */
export interface Draft {
  history: History<LayoutV2>;
  /** Revision of the own layout on the server (0: none). */
  revision: number;
  /** The form factor the shown layout is inherited from (null: own or none at all). */
  inheritedFrom: FormFactor | null;
  /** Whether this form factor is edited as its own layout. */
  own: boolean;
  /** JSON of the layout as stored on the server; null: an own layout not saved yet. */
  saved: string | null;
  conflict: boolean;
  error: string;
}

export type SaveResult = 'saved' | 'conflict' | 'error' | 'nothing';

/** Save order: the form factors others inherit from first. */
const ORDER: FormFactor[] = ['desktop', 'tablet', 'phone'];

const json = (l: LayoutV2) => JSON.stringify(l);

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
 */
export class EditorDrafts {
  ff = $state<FormFactor>('desktop');
  loading = $state(false);
  loadError = $state('');
  saving = $state(false);
  // Drafts hold closures (History), so they live outside $state; #tick makes reads reactive.
  #drafts = new Map<FormFactor, Draft>();
  #tick = $state(0);
  #seq = 0;
  /**
   * Whether anything was stored on the server in this session (a layout
   * saved or removed), also by a save that stopped at a later form factor:
   * the dashboard view must load again when the editor closes.
   */
  storedAny = false;

  readonly dashboardId: string;
  readonly slug: string;

  constructor(dashboardId: string, slug: string) {
    this.dashboardId = dashboardId;
    this.slug = slug;
  }

  #changed() {
    this.#tick++;
  }

  draft(ff: FormFactor = this.ff): Draft | undefined {
    void this.#tick;
    return this.#drafts.get(ff);
  }

  get layout(): LayoutV2 | undefined {
    return this.draft()?.history.current;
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
    return this.draft()?.error ?? '';
  }

  dirty(ff: FormFactor = this.ff): boolean {
    const d = this.draft(ff);
    return !!d && d.own && d.saved !== json(d.history.current);
  }

  get anyDirty(): boolean {
    return ORDER.some((ff) => this.dirty(ff));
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
      const cols = columns(ff);
      const from = d.inherited_from && d.inherited_from !== ff ? d.inherited_from : null;
      const base = from ? reflow(d.layout as LayoutV2, columns(from), cols) : place(d.layout as LayoutV2, cols);
      this.#drafts.set(ff, {
        history: createHistory(base),
        revision: d.revision,
        inheritedFrom: from,
        own: !from,
        saved: from ? null : json(base),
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

  /** A new state of the current layout (one undo step); ignored when not editable or unchanged. */
  apply(next: LayoutV2): void {
    const d = this.draft();
    if (!d?.own || json(next) === json(d.history.current)) return;
    d.history.push(next);
    d.error = '';
    this.#changed();
  }

  undo(): void {
    const d = this.draft();
    if (!d?.own) return;
    d.history.undo();
    this.#changed();
  }

  redo(): void {
    const d = this.draft();
    if (!d?.own) return;
    d.history.redo();
    this.#changed();
  }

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

  /** Drops every unsaved change and loads the current form factor again. */
  async discard(): Promise<void> {
    this.#drafts.clear();
    this.#changed();
    await this.load(this.ff);
  }

  /**
   * Saves every changed form factor. Stops at the first refusal and shows
   * that form factor: 'conflict' (someone saved in between; nothing is
   * overwritten) or 'error' (the layout was refused, message in the draft).
   */
  async save(): Promise<SaveResult> {
    const todo = ORDER.filter((ff) => this.dirty(ff));
    if (todo.length === 0) return 'nothing';
    this.saving = true;
    try {
      for (const ff of todo) {
        const d = this.#drafts.get(ff)!;
        const layout = d.history.current;
        try {
          d.revision = await putLayout(this.dashboardId, ff, d.revision, layout as Layout);
          this.storedAny = true;
          d.saved = json(layout);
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

  /** Inherited previews may be stale once another form factor changed; they load again when shown. */
  #forgetInherited() {
    for (const [ff, d] of this.#drafts) if (!d.own) this.#drafts.delete(ff);
    this.#changed();
  }
}
