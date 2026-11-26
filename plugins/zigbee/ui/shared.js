// @ts-nocheck -- plain browser JS served as-is by the core; the web project only imports it for tests
// Helpers shared by the Zigbee pages. Pure functions (sorting, formatting)
// are exported on their own so they can be unit-tested; DOM is built only
// with createElement/textContent only (device names are user controlled).
export const PLUGIN_ID = 'zigbee';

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

/** Text for an optional key, or null when the plugin has none. */
export function trOpt(key) {
  return texts[key] === undefined ? null : texts[key];
}

// --- plugin calls --------------------------------------------------------

export const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** The plugin's own error code ("plugin_name_taken" -> "name_taken"). */
export function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

export function isLevelTooLow(e) {
  return errorCode(e) === 'level_too_low';
}

/** Readable error: a translation of the code if there is one, else its message. */
export function errorText(e) {
  const code = errorCode(e);
  const known = code && trOpt(`zigbee.err.${code}`);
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

export const baseStyle = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  h2 { margin: 0 0 .75rem; font-size: 1.25rem; }
  h3 { margin: 0 0 .5rem; font-size: 1rem; }
  section, .box { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
  .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .notice { border: 1px solid var(--color-warn, #b80); border-radius: .5rem; padding: .6rem .75rem; background: color-mix(in srgb, var(--color-warn, #b80) 15%, transparent); }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); white-space: nowrap; }
  th button { all: unset; cursor: pointer; font-weight: 700; }
  th button:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
  .badge { display: inline-block; border: 1px solid currentColor; border-radius: 1rem; padding: 0 .55rem; font-size: .8rem; }
  .badge.failed { border-style: double; border-width: 3px; font-weight: 700; }
  .badge.available { font-weight: 700; }
  .badge.unknown, .badge.not_supported { border-style: dashed; }
  .badge.updating { border-style: dotted; border-width: 2px; }
  label.field { display: grid; gap: .2rem; margin-block: .5rem; max-width: 28rem; }
  /* Same look as the app's controls: the theme tokens reach into the shadow DOM. */
  input, select, textarea {
    font: inherit; padding: var(--space-2, .5rem) var(--space-3, .75rem); box-sizing: border-box;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  input:not([type='checkbox'], [type='radio']), select { min-height: var(--control-height, 2.5rem); }
  input:focus-visible, select:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 1px; }
  button {
    font: inherit; font-weight: 600; cursor: pointer; padding: var(--space-1, .25rem) var(--space-3, .75rem); min-height: 2rem;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  button:hover:not(:disabled) { border-color: color-mix(in srgb, var(--color-text, #000) 30%, var(--color-border, #8884)); }
  button:disabled { opacity: .55; cursor: default; }
  button.primary, button[type='submit'] { background: var(--color-accent, #0c625c); color: var(--color-accent-text, #fff); border-color: transparent; min-height: var(--control-height, 2.5rem); padding-inline: var(--space-4, 1rem); }
  button.primary:hover:not(:disabled), button[type='submit']:hover:not(:disabled) { filter: brightness(1.06); }
`;

// --- sorting and formatting (pure) ---------------------------------------

const lower = (s) => String(s || '').toLowerCase();

/** name (case-insensitive), then IEEE; the default order of every list. */
export function compareByName(a, b) {
  const na = lower(a.name);
  const nb = lower(b.name);
  if (na !== nb) return na < nb ? -1 : 1;
  return String(a.ieee || '') < String(b.ieee || '') ? -1 : String(a.ieee || '') > String(b.ieee || '') ? 1 : 0;
}

/** last_seen as epoch milliseconds (Z2M sends ISO strings or epoch numbers), or null. */
export function parseLastSeen(v) {
  if (v === null || v === undefined || v === '') return null;
  if (typeof v === 'number') return Number.isFinite(v) ? v : null;
  const ms = Date.parse(String(v));
  return Number.isNaN(ms) ? null : ms;
}

/** Firmware states from most to least pressing (sort by firmware status). */
export const OTA_RANK = ['failed', 'available', 'updating', 'unknown', 'up_to_date', 'not_supported'];
const otaRank = (s) => {
  const i = OTA_RANK.indexOf(s);
  return i < 0 ? OTA_RANK.indexOf('unknown') : i;
};

export const SORT_KEYS = ['name', 'signal', 'battery', 'last_seen', 'firmware'];

/**
 * Sorts devices by key. "name" ascending is the default. For the other keys
 * the first click shows the most interesting first: weakest signal, lowest
 * battery, most recently seen, firmware needing attention; devices without a
 * value always come last. dir "desc" reverses the order of the known values.
 * ota: map ieee -> {state}.
 */
export function sortDevices(devices, key = 'name', dir = 'asc', ota = {}) {
  const val = {
    name: () => null,
    signal: (d) => (typeof d.linkquality === 'number' ? d.linkquality : null),
    battery: (d) => (typeof d.battery === 'number' ? d.battery : null),
    last_seen: (d) => {
      const ms = parseLastSeen(d.last_seen);
      return ms === null ? null : -ms; // most recent first
    },
    firmware: (d) => otaRank((ota[d.ieee] || {}).state)
  }[key] || (() => null);
  const sign = dir === 'desc' ? -1 : 1;
  return [...devices].sort((a, b) => {
    if (key === 'name') return sign * compareByName(a, b);
    const va = val(a);
    const vb = val(b);
    if (va === null && vb === null) return compareByName(a, b);
    if (va === null) return 1;
    if (vb === null) return -1;
    if (va !== vb) return sign * (va < vb ? -1 : 1);
    return compareByName(a, b);
  });
}

/** Signal class from the link quality (0..255): text first, colour is extra. */
export function signalClass(lqi) {
  if (typeof lqi !== 'number') return 'unknown';
  if (lqi < 30) return 'weak';
  if (lqi < 100) return 'fair';
  return 'good';
}

export function formatDateTime(ms) {
  if (ms === null || ms === undefined) return '';
  const lang = (document.documentElement.lang || 'de').slice(0, 2);
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(ms));
}

export function formatLastSeen(v) {
  const ms = parseLastSeen(v);
  return ms === null ? tr('zigbee.value.unknown') : formatDateTime(ms);
}

const OTA_ICON = { failed: '✖', available: '⬆', updating: '⟳', unknown: '?', up_to_date: '✔', not_supported: '–' };

/** A firmware badge: icon + text + border style, never colour alone. */
export function otaBadge(status) {
  const state = (status && status.state) || 'unknown';
  const label = tr(`zigbee.ota.state.${state}`);
  const progress = state === 'updating' && typeof status.progress === 'number' ? ` ${Math.round(status.progress)} %` : '';
  const version = state === 'available' && status.version ? ` ${status.version}` : '';
  const b = el('span', { className: `badge ${state}`, textContent: `${OTA_ICON[state] || '?'} ${label}${version}${progress}` });
  if (state === 'failed' && status.reason) b.title = otaReasonText(status.reason);
  return b;
}

export function otaReasonText(reason) {
  return trOpt(`zigbee.ota.reason.${reason}`) || reason || '';
}

export function manageNotice() {
  return el('p', { className: 'notice', role: 'note', textContent: tr('zigbee.notice.read_only') });
}

/** Normalizes an IEEE address the way the core does (lowercase, no separators, no 0x). */
export function normalizeIEEE(v) {
  return String(v || '').trim().toLowerCase().replace(/^0x/, '').replace(/[:.-]/g, '');
}

export function pageLink(page, query) {
  const q = query ? `?${new URLSearchParams(query)}` : '';
  return `/p/${PLUGIN_ID}/${page}${q}`;
}

export function link(text, href) {
  return el('a', { href, textContent: text });
}

/** Offers a base64 payload as a file download. */
export function downloadBase64(filename, b64, type = 'application/zip') {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  const url = URL.createObjectURL(new Blob([bytes], { type }));
  const a = el('a', { href: url, download: filename });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// --- network map (pure) ---------------------------------------------------

export const WEAK_LQI = 30; // same threshold as the plugin's weak_link hint

/**
 * One edge per node pair (Zigbee2MQTT lists both directions): the stronger
 * known link quality wins. Links to unknown nodes are dropped. Sorted by
 * source, then target.
 */
export function dedupeLinks(links, nodes) {
  const known = new Set(nodes.map((n) => n.ieee));
  const byPair = new Map();
  for (const l of links) {
    if (!known.has(l.source) || !known.has(l.target) || l.source === l.target) continue;
    const key = l.source < l.target ? `${l.source}|${l.target}` : `${l.target}|${l.source}`;
    const cur = byPair.get(key);
    const lq = typeof l.linkquality === 'number' ? l.linkquality : null;
    if (!cur) byPair.set(key, { source: l.source, target: l.target, linkquality: lq });
    else if (lq !== null && (cur.linkquality === null || lq > cur.linkquality)) cur.linkquality = lq;
  }
  return [...byPair.values()].sort((a, b) => (a.source < b.source ? -1 : a.source > b.source ? 1 : a.target < b.target ? -1 : a.target > b.target ? 1 : 0));
}

/**
 * Simple force layout (Fruchterman-Reingold), deterministic: nodes start on a
 * circle in the given order, the coordinator is pinned in the centre.
 * Returns ieee -> {x, y} inside [pad, width-pad] x [pad, height-pad].
 */
export function forceLayout(nodes, links, width, height, iterations = 300, pad = 40) {
  const pos = new Map();
  const cx = width / 2;
  const cy = height / 2;
  const others = nodes.filter((n) => n.type !== 'Coordinator');
  const r0 = Math.min(width, height) / 3;
  others.forEach((n, i) => {
    const a = (2 * Math.PI * i) / Math.max(others.length, 1);
    pos.set(n.ieee, { x: cx + r0 * Math.cos(a), y: cy + r0 * Math.sin(a), dx: 0, dy: 0 });
  });
  const pinned = new Set();
  for (const n of nodes) {
    if (n.type === 'Coordinator') {
      pos.set(n.ieee, { x: cx, y: cy, dx: 0, dy: 0 });
      pinned.add(n.ieee);
    }
  }
  const ids = nodes.map((n) => n.ieee);
  const k = Math.sqrt((width * height) / Math.max(ids.length, 1)) * 0.6;
  let temp = Math.min(width, height) / 8;
  for (let it = 0; it < iterations; it++) {
    for (const id of ids) {
      const p = pos.get(id);
      p.dx = 0;
      p.dy = 0;
    }
    for (let i = 0; i < ids.length; i++) {
      for (let j = i + 1; j < ids.length; j++) {
        const a = pos.get(ids[i]);
        const b = pos.get(ids[j]);
        let dx = a.x - b.x;
        let dy = a.y - b.y;
        let d = Math.hypot(dx, dy);
        if (d < 0.01) {
          dx = (i % 2 ? 1 : -1) * 0.01;
          dy = 0.01;
          d = Math.hypot(dx, dy);
        }
        const f = (k * k) / d;
        a.dx += (dx / d) * f;
        a.dy += (dy / d) * f;
        b.dx -= (dx / d) * f;
        b.dy -= (dy / d) * f;
      }
    }
    for (const l of links) {
      const a = pos.get(l.source);
      const b = pos.get(l.target);
      if (!a || !b) continue;
      const dx = a.x - b.x;
      const dy = a.y - b.y;
      const d = Math.max(Math.hypot(dx, dy), 0.01);
      const f = (d * d) / k;
      a.dx -= (dx / d) * f;
      a.dy -= (dy / d) * f;
      b.dx += (dx / d) * f;
      b.dy += (dy / d) * f;
    }
    for (const id of ids) {
      if (pinned.has(id)) continue;
      const p = pos.get(id);
      const d = Math.max(Math.hypot(p.dx, p.dy), 0.01);
      const step = Math.min(d, temp);
      p.x = Math.min(width - pad, Math.max(pad, p.x + (p.dx / d) * step));
      p.y = Math.min(height - pad, Math.max(pad, p.y + (p.dy / d) * step));
    }
    temp *= 0.98;
  }
  return new Map(ids.map((id) => [id, { x: pos.get(id).x, y: pos.get(id).y }]));
}

/** Text of a mesh hint (kind + params from the plugin). */
export function hintText(h) {
  return tr(`zigbee.hint.${h.kind}`, h.params || {});
}
