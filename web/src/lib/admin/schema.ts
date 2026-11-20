import { t } from '$lib/i18n';

/** What SchemaForm can edit; anything else is shown read-only. */
export type FieldKind = 'string' | 'uri' | 'password' | 'number' | 'integer' | 'boolean' | 'enum' | 'unsupported';

export interface Field {
  name: string;
  title: string;
  description: string;
  kind: FieldKind;
  required: boolean;
  enumValues: (string | number)[];
  min?: number;
  max?: number;
  minLength?: number;
  maxLength?: number;
  def?: string | number | boolean;
}

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

/** Keywords that make a schema (node) more than the simple cases we edit. */
const COMPLEX = ['$ref', 'allOf', 'anyOf', 'oneOf', 'not', 'if', 'then', 'else', 'const', 'patternProperties', 'dependentSchemas'];

export const MASK = '********';

/** A schema title may be a translation key of the plugin; unknown keys are not shown raw. */
function titleOf(name: string, p: Obj): string {
  const raw = typeof p.title === 'string' ? p.title : '';
  if (!raw) return name;
  const translated = t(raw);
  return translated === raw && /^[\w-]+(\.[\w-]+)+$/.test(raw) ? name : translated;
}

function fieldOf(name: string, p: unknown, required: boolean): Field {
  const base: Field = { name, title: name, description: '', kind: 'unsupported', required, enumValues: [] };
  if (!isObj(p)) return base;
  base.title = titleOf(name, p);
  base.description = typeof p.description === 'string' ? p.description : '';
  if (COMPLEX.some((k) => k in p)) return base;
  const d = p.default;
  if (typeof d === 'string' || typeof d === 'number' || typeof d === 'boolean') base.def = d;
  const num = (k: string) => (typeof p[k] === 'number' ? (p[k] as number) : undefined);
  if (Array.isArray(p.enum)) {
    const vals = p.enum;
    if (vals.length > 0 && vals.every((v) => typeof v === 'string' || typeof v === 'number')) {
      return { ...base, kind: 'enum', enumValues: vals as (string | number)[] };
    }
    return base;
  }
  switch (p.type) {
    case 'string': {
      const kind: FieldKind = p.format === 'password' ? 'password' : p.format === 'uri' ? 'uri' : 'string';
      return { ...base, kind, minLength: num('minLength'), maxLength: num('maxLength') };
    }
    case 'number':
    case 'integer':
      return { ...base, kind: p.type, min: num('minimum'), max: num('maximum') };
    case 'boolean':
      return { ...base, kind: 'boolean' };
    default:
      return base;
  }
}

/** The editable form of a schema, or null if it is not an object with properties we understand. */
export function analyze(schema: unknown): Field[] | null {
  if (!isObj(schema) || schema.type !== 'object' || !isObj(schema.properties)) return null;
  if (COMPLEX.some((k) => k in schema)) return null;
  const required = new Set(Array.isArray(schema.required) ? (schema.required as string[]) : []);
  return Object.entries(schema.properties).map(([name, p]) => fieldOf(name, p, required.has(name)));
}

export type Draft = Record<string, string | boolean>;

/** Form state (text per field) from the stored value, falling back to schema defaults. */
export function draftOf(fields: Field[], value: unknown): Draft {
  const v = isObj(value) ? value : {};
  const out: Draft = {};
  for (const f of fields) {
    if (f.kind === 'unsupported') continue;
    const cur = v[f.name] ?? f.def;
    out[f.name] = f.kind === 'boolean' ? cur === true : cur === undefined || cur === null ? '' : String(cur);
  }
  return out;
}

/** Validation message per field name (empty object: valid). */
export function validate(fields: Field[], draft: Draft): Record<string, string> {
  const errors: Record<string, string> = {};
  for (const f of fields) {
    if (f.kind === 'unsupported' || f.kind === 'boolean') continue;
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
      if (draft[f.name] === true || f.name in orig) out[f.name] = draft[f.name] === true;
      continue;
    }
    const raw = String(draft[f.name] ?? '');
    const s = f.kind === 'password' ? raw : raw.trim();
    if (s === '') continue;
    if (f.kind === 'number' || f.kind === 'integer') out[f.name] = Number(s.replace(',', '.'));
    else if (f.kind === 'enum') out[f.name] = f.enumValues.find((e) => String(e) === s) ?? s;
    else out[f.name] = s;
  }
  return out;
}
