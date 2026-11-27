// @ts-nocheck -- plain browser JS served as-is by the core; the web project only imports it for tests
// Helpers of the Matter page. Pure functions (sorting, the takeover match,
// code checks) are exported on their own so they can be unit-tested; DOM is
// built with createElement/textContent only (device names are user controlled).
export const PLUGIN_ID = 'matter';

// --- texts ---------------------------------------------------------------

let texts = {};

/**
 * Loads the plugin's own texts (i18n/*.json). The core hands them out with
 * the configuration schema (admin API); window.smarthome.t only knows the
 * core's catalog.
 */
export async function loadTexts() {
  try {
    const res = await fetch(`/api/v1/admin/plugins/${PLUGIN_ID}/config-schema`, { credentials: 'same-origin' });
    if (!res.ok) return;
    const body = await res.json();
    const tr = body.translations || {};
    const lang = (document.documentElement.lang || 'de').slice(0, 2);
    texts = { ...(tr.de || {}), ...(tr[lang] || {}) };
  } catch {
    texts = {};
  }
}

export function tr(key, params) {
  let msg = texts[key];
  if (msg === undefined) {
    const t = window.smarthome && window.smarthome.t;
    const fromCore = typeof t === 'function' ? t(key) : key;
    msg = fromCore || key;
  }
  if (params) msg = msg.replace(/\{(\w+)\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
  return msg;
}

function trOpt(key) {
  return texts[key] === undefined ? null : texts[key];
}

// --- calls ---------------------------------------------------------------

export const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** GET of a core API path (/api/v1 prefix added). */
export async function coreGet(path) {
  const res = await fetch(`/api/v1${path}`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

/** The plugin's own error code ("plugin_invalid_code" -> "invalid_code"). */
export function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

/** Readable error: a translation of the code if there is one, else its message. */
export function errorText(e) {
  const code = errorCode(e);
  const known = code && trOpt(`matter.err.${code}`);
  if (known) return known;
  return e && e.message ? e.message : String(e);
}

// --- DOM -----------------------------------------------------------------

export function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  const { attrs, ...rest } = props;
  Object.assign(node, rest);
  for (const [k, v] of Object.entries(attrs || {})) node.setAttribute(k, v);
  node.append(...children);
  return node;
}

export function button(label, onClick, props = {}) {
  const b = el('button', { type: 'button', textContent: label, ...props });
  b.addEventListener('click', onClick);
  return b;
}

/** Runs fn with the button disabled; reports failures into the status node. */
export async function guarded(btn, status, fn) {
  btn.disabled = true;
  status.className = '';
  status.textContent = '';
  try {
    await fn();
  } catch (e) {
    status.className = 'error';
    status.textContent = errorText(e);
  } finally {
    btn.disabled = false;
  }
}

export function formatDateTime(ms) {
  const lang = (document.documentElement.lang || 'de').slice(0, 2);
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(ms));
}

export const baseStyle = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  h2 { margin: 0 0 .75rem; font-size: 1.25rem; }
  h3 { margin: 0 0 .5rem; font-size: 1rem; }
  section { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
  .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .notice { border: 1px solid var(--color-warn, #b80); border-radius: .5rem; padding: .6rem .75rem; background: color-mix(in srgb, var(--color-warn, #b80) 15%, transparent); }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); vertical-align: top; }
  th button { all: unset; cursor: pointer; font-weight: 700; }
  th button:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
  .badge { display: inline-block; white-space: nowrap; border: 1px solid currentColor; border-radius: 1rem; padding: 0 .55rem; font-size: .8rem; }
  .badge.unreachable { border-style: dashed; }
  .code { font-family: ui-monospace, monospace; font-size: 1.1rem; letter-spacing: .05em; user-select: all; }
  pre.raw { font-family: ui-monospace, monospace; font-size: .8rem; max-height: 28rem; overflow: auto; background: var(--color-surface-raised); padding: .6rem; border-radius: .4rem; white-space: pre; }
  label.field { display: grid; gap: .35rem; margin-block: .5rem; }
  /* Same look as the app's controls: the theme tokens reach into the shadow DOM. */
  input {
    font: inherit; padding: var(--space-2, .5rem) var(--space-3, .75rem); min-height: var(--control-height, 2.5rem); box-sizing: border-box;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  input:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 1px; }
  input.code-input { font-family: ui-monospace, monospace; letter-spacing: .05em; flex: 1 1 12rem; max-width: 22rem; }
  button {
    font: inherit; font-weight: 600; cursor: pointer; padding: var(--space-1, .25rem) var(--space-3, .75rem); min-height: 2rem;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  button:hover:not(:disabled) { border-color: color-mix(in srgb, var(--color-text, #000) 30%, var(--color-border, #8884)); }
  button:disabled { opacity: .55; cursor: default; }
  button.primary { background: var(--color-accent, #0c625c); color: var(--color-accent-text, #fff); border-color: transparent; min-height: var(--control-height, 2.5rem); padding-inline: var(--space-4, 1rem); }
  button.primary:hover:not(:disabled) { filter: brightness(1.06); }
  ul { margin: 0; padding-left: 1.1rem; }
`;

// --- pure helpers ----------------------------------------------------------

const lower = (s) => String(s || '').toLowerCase();

/**
 * Sorts nodes: by name (case-insensitive, then node ID) is the default;
 * "reachable" shows unreachable nodes first. dir "desc" reverses.
 */
export function sortNodes(nodes, key = 'name', dir = 'asc') {
  const sign = dir === 'desc' ? -1 : 1;
  const byName = (a, b) => {
    const na = lower(a.name);
    const nb = lower(b.name);
    if (na !== nb) return na < nb ? -1 : 1;
    const ia = BigInt(a.node_id || 0);
    const ib = BigInt(b.node_id || 0);
    return ia < ib ? -1 : ia > ib ? 1 : 0;
  };
  return [...nodes].sort((a, b) => {
    if (key === 'reachable' && Boolean(a.reachable) !== Boolean(b.reachable)) return sign * (a.reachable ? 1 : -1);
    return (key === 'name' ? sign : 1) * byName(a, b);
  });
}

/** A pairing code as typed or pasted: trimmed; digits lose spaces and dashes. */
export function normalizeCode(input) {
  const s = String(input || '').trim();
  if (/^mt:/i.test(s)) return 'MT:' + s.slice(3);
  // Copied codes may carry typographic dashes (‐ ‑ ‒ – — ― −).
  return s.replace(/[\s\-\u2010-\u2015\u2212]/g, '');
}

/** Whether a normalized code looks like a manual code (11/21 digits) or a QR payload. */
export function looksLikeCode(code) {
  return /^MT:[0-9A-Z.\-]+$/.test(code) || /^(\d{11}|\d{21})$/.test(code);
}

/**
 * The nodes with the name the device has in HomeSphere (its device carries a
 * source of this plugin whose external ID is the node ID); nodes without such
 * a device keep the name the node reports.
 */
export function withDeviceNames(nodes, devices) {
  const names = new Map();
  for (const d of devices || []) {
    for (const s of d.sources || []) {
      if (s.plugin_id === PLUGIN_ID && d.name) names.set(String(s.external_id), d.name);
    }
  }
  return (nodes || []).map((n) => (names.has(String(n.node_id)) ? { ...n, name: names.get(String(n.node_id)) } : n));
}

const normSerial = (v) => String(v || '').trim().toLowerCase();

/**
 * Matter devices the Home Assistant bridge knows but this plugin does not:
 * devices with a source of plugin "hass" that carries an identifier of kind
 * "matter" (the HA bridge maps HA's Matter identifiers to it) and a serial
 * that none of our nodes has, and no source of this plugin. Sorted by name.
 */
export function takeoverCandidates(devices, ourSerials) {
  const ours = new Set((ourSerials || []).map(normSerial));
  const out = [];
  for (const d of devices || []) {
    const sources = d.sources || [];
    if (sources.some((s) => s.plugin_id === PLUGIN_ID)) continue;
    const ids = sources.filter((s) => s.plugin_id === 'hass').flatMap((s) => s.identifiers || []);
    if (!ids.some((i) => i.kind === 'matter')) continue;
    const serials = ids.filter((i) => i.kind === 'serial' && normSerial(i.value) !== '').map((i) => String(i.value).trim());
    if (serials.length === 0 || serials.some((s) => ours.has(normSerial(s)))) continue;
    out.push({ id: d.id, name: d.name || '', manufacturer: d.manufacturer || '', model: d.model || '', serial: serials[0] });
  }
  return out.sort((a, b) => (lower(a.name) < lower(b.name) ? -1 : lower(a.name) > lower(b.name) ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}
