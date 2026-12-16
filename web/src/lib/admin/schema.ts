import { get } from 'svelte/store';
import { locale, t } from '$lib/i18n';
import { normalizeIcon } from '$lib/icons';
import { isPaletteColor } from '$lib/palette';

/** A plugin's texts per language ({de: {key: text}}). */
export type Translations = Record<string, Record<string, string>>;

/** What SchemaForm can edit; anything else is shown read-only. */
export type FieldKind = 'string' | 'uri' | 'password' | 'number' | 'integer' | 'boolean' | 'enum' | 'array' | 'icon' | 'map' | 'rows' | 'unsupported';

export interface Field {
  name: string;
  title: string;
  description: string;
  kind: FieldKind;
  required: boolean;
  enumValues: (string | number)[];
  /** Display text per enum value (same order). */
  enumLabels: string[];
  itemKind?: 'string' | 'number' | 'integer';
  uniqueItems?: boolean;
  minItems?: number;
  maxItems?: number;
  min?: number;
  max?: number;
  minLength?: number;
  maxLength?: number;
  def?: string | number | boolean;
  /** For an array of strings whose items name a choice set (format): the values to tick, with labels. */
  options?: Choice[];
  /** Text of the empty choice of an optional choice field ("x-empty-label": a translation key), e.g. "Automatisch"; default: blank. */
  emptyLabel?: string;
  /** Heading of the group of fields this one belongs to ("x-group": a key under editor.config_group). */
  group?: string;
  /** Array whose order matters ("x-ordered": true): the form lets you move entries. */
  ordered?: boolean;
  /** kind map: per-entry text ("entry-labels") or icon ("entry-icons") for the entries in `options`. */
  mapKind?: 'text' | 'icon' | 'color';
  /** kind rows: the columns of each row (an object of strings / enums). */
  columns?: RowColumn[];
}

/** One column of a `rows` field: a text or a choice among the property's enum. */
export interface RowColumn {
  name: string;
  title: string;
  required: boolean;
  enumValues: string[];
  enumLabels: string[];
  maxLength?: number;
}

/** A value of a dynamic choice set with its display text. */
export interface Choice {
  value: string;
  label: string;
}

/**
 * Dynamic choice sets by format name: a string property with "format":
 * name becomes a choice among them, an array whose items have that format
 * a set of ticks (e.g. "task-list": the task lists the viewer sees).
 */
export type Choices = Record<string, Choice[]>;

/**
 * Formats of an object property that maps entries (the `entry` choice set:
 * what the widget currently shows) to a text ("entry-labels") or an icon
 * ("entry-icons"), e.g. custom names per entry of a list widget.
 */
export const MAP_FORMATS = ['entry-labels', 'entry-icons', 'entry-colors'] as const;

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

/** Keywords that make a schema (node) more than the simple cases we edit. */
const COMPLEX = ['$ref', 'allOf', 'anyOf', 'oneOf', 'not', 'if', 'then', 'else', 'const', 'patternProperties', 'dependentSchemas'];

export const MASK = '********';

/** Text for key from the plugin's catalog, then the core's; undefined if neither knows it. */
function lookup(key: string, tr: Translations): string | undefined {
  const lang = get(locale);
  const own = tr[lang]?.[key] ?? tr.de?.[key];
  if (own) return own;
  const core = t(key);
  return core === key ? undefined : core;
}

/** A schema title may be a translation key of the plugin; unknown keys fall back to the property name. */
function titleOf(name: string, p: Obj, tr: Translations): string {
  const raw = typeof p.title === 'string' ? p.title : '';
  if (!raw) return name;
  const translated = lookup(raw, tr);
  if (translated) return translated;
  return /^[\w-]+(\.[\w-]+)+$/.test(raw) ? name : raw;
}

/** The columns of an array whose items are flat objects of strings (a property may be an enum); null for anything else. */
function rowColumns(it: unknown, tr: Translations): RowColumn[] | null {
  if (!isObj(it) || it.type !== 'object' || !isObj(it.properties) || COMPLEX.some((k) => k in it)) return null;
  const required = new Set(Array.isArray(it.required) ? (it.required as string[]) : []);
  const cols: RowColumn[] = [];
  for (const [name, p] of Object.entries(it.properties)) {
    if (!isObj(p) || p.type !== 'string' || COMPLEX.some((k) => k in p)) return null;
    const titleKey = typeof p.title === 'string' ? p.title : '';
    const enumValues = Array.isArray(p.enum) && p.enum.every((v) => typeof v === 'string') ? (p.enum as string[]) : [];
    const labelKey = typeof p['x-enum-titles'] === 'string' ? p['x-enum-titles'] : titleKey;
    cols.push({
      name,
      title: titleOf(name, p, tr),
      required: required.has(name),
      enumValues,
      enumLabels: enumValues.map((v) => (labelKey && lookup(`${labelKey}.${v}`, tr)) || v),
      maxLength: typeof p.maxLength === 'number' ? p.maxLength : undefined
    });
  }
  return cols.length > 0 ? cols : null;
}

function fieldOf(name: string, p: unknown, required: boolean, tr: Translations, choices: Choices): Field {
  const base: Field = { name, title: name, description: '', kind: 'unsupported', required, enumValues: [], enumLabels: [] };
  if (!isObj(p)) return base;
  base.title = titleOf(name, p, tr);
  const titleKey = typeof p.title === 'string' ? p.title : '';
  base.description = typeof p.description === 'string' ? p.description : '';
  if (COMPLEX.some((k) => k in p)) return base;
  if (typeof p['x-group'] === 'string') base.group = p['x-group'];
  if (typeof p['x-empty-label'] === 'string') base.emptyLabel = lookup(p['x-empty-label'], tr) ?? '';
  const d = p.default;
  if (typeof d === 'string' || typeof d === 'number' || typeof d === 'boolean') base.def = d;
  const num = (k: string) => (typeof p[k] === 'number' ? (p[k] as number) : undefined);
  if (Array.isArray(p.enum)) {
    const vals = p.enum;
    if (vals.length > 0 && vals.every((v) => typeof v === 'string' || typeof v === 'number')) {
      const enumValues = vals as (string | number)[];
      // Labels: "<x-enum-titles>.<value>" (a key prefix of its own), else "<title key>.<value>".
      const labelKey = typeof p['x-enum-titles'] === 'string' ? p['x-enum-titles'] : titleKey;
      const enumLabels = enumValues.map((v) => (labelKey && lookup(`${labelKey}.${v}`, tr)) || String(v));
      return { ...base, kind: 'enum', enumValues, enumLabels };
    }
    return base;
  }
  const choiceSet = (node: Obj) => (typeof node.format === 'string' && Object.hasOwn(choices, node.format) ? choices[node.format] : undefined);
  switch (p.type) {
    case 'string': {
      const set = choiceSet(p);
      if (set) return { ...base, kind: 'enum', enumValues: set.map((c) => c.value), enumLabels: set.map((c) => c.label) };
      if (p.format === 'icon') return { ...base, kind: 'icon', maxLength: num('maxLength') };
      const kind: FieldKind = p.format === 'password' ? 'password' : p.format === 'uri' ? 'uri' : 'string';
      return { ...base, kind, minLength: num('minLength'), maxLength: num('maxLength') };
    }
    case 'number':
    case 'integer':
      return { ...base, kind: p.type, min: num('minimum'), max: num('maximum') };
    case 'boolean':
      return { ...base, kind: 'boolean' };
    case 'array': {
      const it = p.items;
      const cols = rowColumns(it, tr);
      if (cols) return { ...base, kind: 'rows', columns: cols, maxItems: num('maxItems') };
      if (!isObj(it) || COMPLEX.some((k) => k in it) || 'enum' in it) return base;
      if (it.type !== 'string' && it.type !== 'number' && it.type !== 'integer') return base;
      const def = Array.isArray(p.default) ? p.default.map(String).join('\n') : undefined;
      const options = it.type === 'string' ? choiceSet(it) : undefined;
      return {
        ...base,
        def,
        kind: 'array',
        itemKind: it.type,
        uniqueItems: p.uniqueItems === true,
        ordered: p['x-ordered'] === true,
        minItems: num('minItems'),
        maxItems: num('maxItems'),
        ...(options ? { options } : {})
      };
    }
    case 'object': {
      const ap = p.additionalProperties;
      if (typeof p.format !== 'string' || !(MAP_FORMATS as readonly string[]).includes(p.format) || !isObj(ap) || ap.type !== 'string') return base;
      return { ...base, kind: 'map', mapKind: p.format === 'entry-icons' ? 'icon' : p.format === 'entry-colors' ? 'color' : 'text', maxLength: typeof ap.maxLength === 'number' ? ap.maxLength : undefined, options: choices.entry ?? [] };
    }
    default:
      return base;
  }
}

/** Whether a property of the object schema (or the items of an array property) has this format. */
export function usesFormat(schema: unknown, format: string): boolean {
  if (!isObj(schema) || !isObj(schema.properties)) return false;
  return Object.values(schema.properties).some((p) => isObj(p) && (p.format === format || (isObj(p.items) && p.items.format === format)));
}

/** Whether a property is a per-entry map (names or icons of the entries a widget shows). */
export function usesEntryMaps(schema: unknown): boolean {
  return MAP_FORMATS.some((f) => usesFormat(schema, f));
}

/** The editable form of a schema, or null if it is not an object with properties we understand. */
export function analyze(schema: unknown, tr: Translations = {}, choices: Choices = {}): Field[] | null {
  if (!isObj(schema) || schema.type !== 'object' || !isObj(schema.properties)) return null;
  if (COMPLEX.some((k) => k in schema)) return null;
  const required = new Set(Array.isArray(schema.required) ? (schema.required as string[]) : []);
  return Object.entries(schema.properties).map(([name, p]) => fieldOf(name, p, required.has(name), tr, choices));
}

export type Draft = Record<string, string | boolean | Record<string, string>>;

/** Form state (text per field) from the stored value, falling back to schema defaults. */
export function draftOf(fields: Field[], value: unknown): Draft {
  const v = isObj(value) ? value : {};
  const out: Draft = {};
  for (const f of fields) {
    if (f.kind === 'unsupported') continue;
    if (f.kind === 'rows') {
      out[f.name] = JSON.stringify(rowsOf(v[f.name], f));
      continue;
    }
    if (f.kind === 'map') {
      const m: Record<string, string> = {};
      const stored = v[f.name];
      if (isObj(stored)) for (const [k, val] of Object.entries(stored)) if (typeof val === 'string') m[k] = val;
      out[f.name] = m;
      continue;
    }
    const cur = v[f.name] ?? f.def;
    if (f.kind === 'array') out[f.name] = Array.isArray(v[f.name]) ? (v[f.name] as unknown[]).join('\n') : typeof f.def === 'string' ? f.def : '';
    else out[f.name] = f.kind === 'boolean' ? cur === true : cur === undefined || cur === null ? '' : String(cur);
  }
  return out;
}

/** The rows of a stored array: objects reduced to the field's string columns. */
export function rowsOf(stored: unknown, f: Field): Record<string, string>[] {
  if (!Array.isArray(stored)) return [];
  return stored.filter(isObj).map((r) => Object.fromEntries((f.columns ?? []).map((c) => [c.name, typeof r[c.name] === 'string' ? (r[c.name] as string) : ''])));
}

/** The rows of the draft's JSON text; rows without any value are dropped. */
export function draftRows(raw: unknown, f: Field): Record<string, string>[] {
  try {
    const parsed = JSON.parse(String(raw ?? '[]')) as unknown;
    return rowsOf(parsed, f).filter((r) => Object.values(r).some((x) => x.trim() !== ''));
  } catch {
    return [];
  }
}

/** One entry per line, trimmed, empty lines dropped. */
function lines(text: string): string[] {
  return text.split('\n').map((l) => l.trim()).filter(Boolean);
}

const mapOf = (v: unknown): Record<string, string> => (isObj(v) ? (v as Record<string, string>) : {});

/** Validation message per field name (empty object: valid). */
export function validate(fields: Field[], draft: Draft): Record<string, string> {
  const errors: Record<string, string> = {};
  for (const f of fields) {
    if (f.kind === 'unsupported' || f.kind === 'boolean') continue;
    if (f.kind === 'rows') {
      const rows = draftRows(draft[f.name], f);
      if (f.maxItems !== undefined && rows.length > f.maxItems) errors[f.name] = t('admin.schema.max_items', { n: f.maxItems });
      for (const r of rows) {
        for (const c of f.columns ?? []) {
          const s = (r[c.name] ?? '').trim();
          if (s === '' && c.required) errors[f.name] = t('admin.schema.required');
          else if (c.enumValues.length > 0 && s !== '' && !c.enumValues.includes(s)) errors[f.name] = t('admin.schema.required');
          else if (c.maxLength !== undefined && s.length > c.maxLength) errors[f.name] = t('admin.schema.max_length', { n: c.maxLength });
        }
      }
      continue;
    }
    if (f.kind === 'map') {
      const m = mapOf(draft[f.name]);
      for (const val of Object.values(m)) {
        const s = val.trim();
        if (s === '') continue;
        if (f.mapKind === 'icon' && normalizeIcon(s) === null) errors[f.name] = t('admin.schema.icon');
        else if (f.mapKind === 'color' && !isPaletteColor(s)) errors[f.name] = t('admin.schema.color');
        else if (f.mapKind !== 'icon' && f.maxLength !== undefined && s.length > f.maxLength) errors[f.name] = t('admin.schema.max_length', { n: f.maxLength });
      }
      continue;
    }
    if (f.kind === 'array') {
      const items = lines(String(draft[f.name] ?? ''));
      if (items.length === 0 && f.required) errors[f.name] = t('admin.schema.required');
      else if (f.minItems !== undefined && items.length < f.minItems && (items.length > 0 || f.required)) errors[f.name] = t('admin.schema.min_items', { n: f.minItems });
      else if (f.maxItems !== undefined && items.length > f.maxItems) errors[f.name] = t('admin.schema.max_items', { n: f.maxItems });
      else if (f.uniqueItems && new Set(items).size !== items.length) errors[f.name] = t('admin.schema.unique');
      else if (f.itemKind !== 'string' && items.some((i) => !Number.isFinite(Number(i)) || (f.itemKind === 'integer' && !Number.isInteger(Number(i))))) {
        errors[f.name] = f.itemKind === 'integer' ? t('admin.schema.integer') : t('admin.schema.number');
      }
      continue;
    }
    const raw = String(draft[f.name] ?? '');
    const s = f.kind === 'password' ? raw : raw.trim();
    if (s === '') {
      if (f.required) errors[f.name] = t('admin.schema.required');
      continue;
    }
    if (f.kind === 'uri') {
      try {
        new URL(s);
      } catch {
        errors[f.name] = t('admin.schema.uri');
      }
    } else if (f.kind === 'number' || f.kind === 'integer') {
      const n = Number(s.replace(',', '.'));
      if (!Number.isFinite(n)) errors[f.name] = t('admin.schema.number');
      else if (f.kind === 'integer' && !Number.isInteger(n)) errors[f.name] = t('admin.schema.integer');
      else if (f.min !== undefined && n < f.min) errors[f.name] = t('admin.schema.min', { min: f.min });
      else if (f.max !== undefined && n > f.max) errors[f.name] = t('admin.schema.max', { max: f.max });
    } else if (f.kind === 'icon') {
      if (normalizeIcon(s) === null) errors[f.name] = t('admin.schema.icon');
    } else if (f.kind === 'string' || f.kind === 'password') {
      if (f.minLength !== undefined && s.length < f.minLength) errors[f.name] = t('admin.schema.min_length', { n: f.minLength });
      else if (f.maxLength !== undefined && s.length > f.maxLength) errors[f.name] = t('admin.schema.max_length', { n: f.maxLength });
    } else if (f.kind === 'enum' && !f.enumValues.some((e) => String(e) === s)) {
      errors[f.name] = t('admin.schema.required');
    }
  }
  return errors;
}

/**
 * The value to send: typed values for edited fields; empty optional fields
 * left out; unsupported fields passed through as stored. A password still
 * showing MASK goes back unchanged, which keeps the stored secret.
 */
export function build(fields: Field[], draft: Draft, original: unknown): Obj {
  const orig = isObj(original) ? original : {};
  const out: Obj = {};
  for (const f of fields) {
    if (f.kind === 'unsupported') {
      if (orig[f.name] !== undefined) out[f.name] = orig[f.name];
      continue;
    }
    if (f.kind === 'boolean') {
      // A box that is on by default must say so when switched off, else the default would apply again.
      if (draft[f.name] === true || f.name in orig || f.def === true) out[f.name] = draft[f.name] === true;
      continue;
    }
    if (f.kind === 'rows') {
      const rows = draftRows(draft[f.name], f).map((r) => Object.fromEntries(Object.entries(r).map(([k, x]) => [k, x.trim()]).filter(([, x]) => x !== '')));
      if (rows.length > 0 || f.name in orig) out[f.name] = rows;
      continue;
    }
    if (f.kind === 'map') {
      const m: Record<string, string> = {};
      for (const [k, val] of Object.entries(mapOf(draft[f.name]))) {
        const s = val.trim();
        if (s !== '') m[k] = f.mapKind === 'icon' ? (normalizeIcon(s) ?? s) : s;
      }
      if (Object.keys(m).length > 0) out[f.name] = m;
      continue;
    }
    if (f.kind === 'array') {
      const items = lines(String(draft[f.name] ?? ''));
      if (items.length > 0 || f.name in orig) out[f.name] = f.itemKind === 'string' ? items : items.map(Number);
      continue;
    }
    const raw = String(draft[f.name] ?? '');
    const s = f.kind === 'password' ? raw : raw.trim();
    if (s === '') continue;
    if (f.kind === 'number' || f.kind === 'integer') out[f.name] = Number(s.replace(',', '.'));
    else if (f.kind === 'icon') out[f.name] = normalizeIcon(s) ?? s;
    else if (f.kind === 'enum') out[f.name] = f.enumValues.find((e) => String(e) === s) ?? s;
    else out[f.name] = s;
  }
  return out;
}
