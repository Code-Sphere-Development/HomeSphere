// @ts-nocheck -- plain browser JS served as-is by the core
// hue-page: the Hue bridge of this system: status, discovery of bridges on
// the network, pairing (link button, 30 s countdown) and unpairing. DOM is
// built with createElement/textContent only (names come from the network).
const PLUGIN_ID = 'hue';
const POLL_MS = 1000;
const PAIR_SECONDS = 30;

// --- texts: the plugin's own translations come with the config schema --------

let texts = {};

async function loadTexts() {
  try {
    const res = await fetch(`/api/v1/admin/plugins/${PLUGIN_ID}/config-schema`, { credentials: 'same-origin' });
    if (!res.ok) return;
    const tr = (await res.json()).translations || {};
    const lang = (document.documentElement.lang || 'de').slice(0, 2);
    texts = { ...(tr.de || {}), ...(tr[lang] || {}) };
  } catch {
    texts = {};
  }
}

function tr(key, params) {
  let msg = texts[key];
  if (msg === undefined) {
    const t = window.smarthome && window.smarthome.t;
    msg = (typeof t === 'function' ? t(key) : key) || key;
  }
  if (params) msg = msg.replace(/\{(\w+)\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
  return msg;
}

const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** The plugin's own error code ("plugin_invalid_args" -> "invalid_args"). */
function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

function errorText(e) {
  const code = errorCode(e);
  if (code && texts[`hue.err.${code}`] !== undefined) return texts[`hue.err.${code}`];
  return e && e.message ? e.message : String(e);
}

// --- DOM -----------------------------------------------------------------------

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

function button(label, onClick) {
  const b = el('button', { type: 'button', textContent: label });
  b.addEventListener('click', onClick);
  return b;
}

const style = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  h2 { margin: 0 0 .75rem; font-size: 1.25rem; }
  h3 { margin: 0 0 .5rem; font-size: 1rem; }
  section { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
  .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .notice { border: 1px solid var(--color-warn, #b80); border-radius: .5rem; padding: .6rem .75rem; background: color-mix(in srgb, var(--color-warn, #b80) 15%, transparent); font-weight: 600; }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); white-space: nowrap; }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: .25rem .75rem; margin: 0; }
  dd { margin: 0; }
  label.field { display: grid; gap: .2rem; margin-block: .5rem; max-width: 28rem; }
  input { font: inherit; }
`;

/** Bridges sorted by address, numerically for IPv4 (192.168.1.3 before 192.168.1.20). */
function compareHost(a, b) {
  const pa = String(a.host).split('.');
  const pb = String(b.host).split('.');
  if (pa.length === 4 && pb.length === 4 && [...pa, ...pb].every((p) => /^\d+$/.test(p))) {
    for (let i = 0; i < 4; i++) if (Number(pa[i]) !== Number(pb[i])) return Number(pa[i]) - Number(pb[i]);
    return 0;
  }
  return String(a.host) < String(b.host) ? -1 : String(a.host) > String(b.host) ? 1 : 0;
}

class HuePage extends HTMLElement {
  found = null; // null: not searched yet
  searching = false;
  pairing = null; // {state, error, remaining}
  confirmUnpair = false;
  message = null; // {kind: 'error' | 'ok', text}

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
  }

  disconnectedCallback() {
    this.stopPolling();
  }

  async refresh() {
    try {
      this.status = await call('status');
      this.pairing = this.status.pairing;
    } catch (e) {
      this.message = { kind: 'error', text: `${tr('hue.error')}: ${errorText(e)}` };
    }
    this.render();
    if (this.pairing && this.pairing.state === 'pairing') this.startPolling();
  }

  render() {
    const s = this.status || {};
    const parts = [el('style', { textContent: style }), el('h2', { textContent: tr('hue.title') })];
    if (this.message) {
      parts.push(el('p', { className: this.message.kind, role: this.message.kind === 'error' ? 'alert' : 'status', textContent: this.message.text }));
    }
    parts.push(this.statusSection(s));
    if (s.paired) {
      parts.push(this.unpairSection());
    } else {
      parts.push(this.discoverSection(), this.pairSection());
    }
    this.shadowRoot.replaceChildren(...parts);
  }

  statusSection(s) {
    const body = s.paired
      ? el('dl', {},
        el('dt', { textContent: tr('hue.status.bridge_id') }), el('dd', { textContent: s.bridge_id }),
        el('dt', { textContent: tr('hue.status.host') }), el('dd', { textContent: s.host }),
        el('dt', { textContent: tr('hue.status.connection') }),
        el('dd', { textContent: `${s.connected ? '✔' : '✖'} ${tr(s.connected ? 'hue.status.connected' : 'hue.status.disconnected')}` }))
      : el('p', { textContent: tr('hue.status.not_paired') });
    const problem = s.paired && !s.connected && s.connection_error
      ? el('p', { className: 'error', role: 'alert', textContent: s.connection_error === 'certificate_mismatch'
        ? tr('hue.status.certificate_mismatch') // at runtime: the connection is refused, not a pairing
        : `${errorText({ code: s.connection_error })} ${tr('hue.status.repair_hint')}` })
      : null;
    return el('section', {}, el('h3', { textContent: tr('hue.status.title') }), body, ...(problem ? [problem] : []),
      el('p', {}, button(tr('hue.refresh'), () => this.refresh())));
  }

  // --- discovery ---

  discoverSection() {
    const kids = [el('h3', { textContent: tr('hue.discover.title') })];
    const btn = button(tr('hue.discover.start'), () => this.discover());
    btn.disabled = this.searching;
    kids.push(el('p', {}, btn));
    if (this.searching) kids.push(el('p', { role: 'status', textContent: tr('hue.discover.searching') }));
    if (this.found && !this.searching) {
      if (this.found.length === 0) {
        kids.push(el('p', { role: 'status', textContent: tr('hue.discover.none') }));
      } else {
        const rows = [...this.found].sort(compareHost).map((b) => {
          const use = button(tr('hue.pair.use'), () => this.startPairing(b.host));
          use.disabled = this.pairing && this.pairing.state === 'pairing';
          return el('tr', {}, el('td', { textContent: b.host }), el('td', { textContent: b.id || tr('hue.discover.unknown_id') }), el('td', {}, use));
        });
        kids.push(el('div', { className: 'table-wrap' }, el('table', {},
          el('thead', {}, el('tr', {}, el('th', { textContent: tr('hue.discover.host') }), el('th', { textContent: tr('hue.discover.id') }), el('th'))),
          el('tbody', {}, ...rows))));
      }
    }
    return el('section', {}, ...kids);
  }

  async discover() {
    this.searching = true;
    this.message = null;
    this.render();
    try {
      this.found = await call('discover');
    } catch (e) {
      this.found = null;
      this.message = { kind: 'error', text: errorText(e) };
    }
    this.searching = false;
    this.render();
  }

  // --- pairing ---

  pairSection() {
    const busy = this.pairing && this.pairing.state === 'pairing';
    const kids = [el('h3', { textContent: tr('hue.pair.title') })];
    const input = el('input', { id: 'host', type: 'text', value: this.hostValue || '', disabled: busy, placeholder: '192.168.178.20', autocomplete: 'off' });
    input.addEventListener('input', () => { this.hostValue = input.value; });
    const start = button(tr('hue.pair.start'), () => this.startPairing(input.value.trim()));
    start.disabled = busy;
    kids.push(el('label', { className: 'field', htmlFor: 'host' }, tr('hue.pair.host'), input), el('p', {}, start));
    if (busy) {
      kids.push(el('p', { className: 'notice', role: 'status', textContent: tr('hue.pair.instruction') }),
        el('p', { role: 'timer', textContent: tr('hue.pair.countdown', { seconds: this.pairing.remaining }) }));
    } else if (this.pairing && this.pairing.state === 'failed') {
      kids.push(el('p', { className: 'error', role: 'alert', textContent: errorText({ code: this.pairing.error }) }));
    }
    return el('section', {}, ...kids);
  }

  async startPairing(host) {
    this.message = null;
    try {
      this.pairing = await call('pair', { host });
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
      this.render();
      return;
    }
    this.pairing.remaining = Math.min(this.pairing.remaining, PAIR_SECONDS);
    this.render();
    this.startPolling();
  }

  startPolling() {
    this.stopPolling();
    this.polling = true;
    const tick = async () => {
      if (!this.polling) return;
      try {
        this.status = await call('status');
        this.pairing = this.status.pairing;
        if (this.pairing.state !== 'pairing') {
          this.polling = false;
          if (this.pairing.state === 'paired') this.message = { kind: 'ok', text: tr('hue.pair.success') };
        }
        this.render();
      } catch (e) {
        this.polling = false;
        this.message = { kind: 'error', text: errorText(e) };
        this.render();
      }
      if (this.polling) this.pollTimer = setTimeout(tick, POLL_MS);
    };
    this.pollTimer = setTimeout(tick, POLL_MS);
  }

  stopPolling() {
    this.polling = false;
    clearTimeout(this.pollTimer);
  }

  // --- unpairing (asks first) ---

  unpairSection() {
    const kids = [el('h3', { textContent: tr('hue.unpair.title') })];
    if (!this.confirmUnpair) {
      kids.push(el('p', {}, button(tr('hue.unpair.start'), () => { this.confirmUnpair = true; this.render(); })));
    } else {
      kids.push(el('p', { className: 'notice', role: 'alert', textContent: tr('hue.unpair.warning') }),
        el('div', { className: 'row' },
          button(tr('hue.unpair.confirm'), () => this.unpair()),
          button(tr('hue.unpair.cancel'), () => { this.confirmUnpair = false; this.render(); })));
    }
    return el('section', {}, ...kids);
  }

  async unpair() {
    this.confirmUnpair = false;
    try {
      await call('unpair');
      this.message = null;
      this.found = null;
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    await this.refresh();
  }
}

if (!customElements.get('hue-page')) customElements.define('hue-page', HuePage);
