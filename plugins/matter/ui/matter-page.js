// matter-page: Matter devices (sorted by name), adding a device by pairing
// code, sharing a device with another app, removing our fabric from it and
// the takeover assistant for Matter devices Home Assistant already has.
import {
  baseStyle, button, call, coreGet, el, errorText, formatDateTime, guarded, loadTexts,
  looksLikeCode, normalizeCode, sortNodes, takeoverCandidates, tr, withDeviceNames
} from './matter-shared.js';

const POLL_MS = 1000;
const POLL_LIMIT_MS = 3 * 60 * 1000;

const COLUMNS = [
  { key: 'name', label: 'matter.col.name', sortable: true },
  { key: 'product', label: 'matter.col.product' },
  { key: 'serial', label: 'matter.col.serial' },
  { key: 'reachable', label: 'matter.col.reachable', sortable: true },
  { key: 'fabrics', label: 'matter.col.fabrics' },
  { key: 'actions', label: 'matter.col.actions' }
];

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

class MatterPage extends HTMLElement {
  sortKey = 'name';
  sortDir = 'asc';
  nodes = [];
  candidates = [];
  addOutcome = null;

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
  }

  disconnectedCallback() {
    this.gone = true;
  }

  render(...nodes) {
    this.shadowRoot.replaceChildren(el('style', { textContent: baseStyle }), ...nodes);
  }

  async refresh() {
    if (!this.content) this.render(el('p', { textContent: tr('matter.loading') }));
    try {
      // The devices give our own names and feed the takeover assistant; both
      // are optional, the node list works without them.
      const [nodes, own, devices] = await Promise.all([
        call('list_nodes'),
        call('takeover_candidates'),
        coreGet('/admin/devices').then((r) => r.devices || [], () => [])
      ]);
      this.nodes = withDeviceNames(nodes, devices);
      this.devices = devices;
      this.candidates = takeoverCandidates(devices, (own && own.serials) || []);
      this.content = this.view();
      this.render(this.content);
    } catch (e) {
      this.render(el('p', { className: 'error', role: 'alert', textContent: `${tr('matter.error')}: ${errorText(e)}` }));
      return;
    }
    // The fabrics of other apps need a round trip to every node (seconds when
    // one does not answer): fetched in the background, the list updates then.
    try {
      const live = await call('list_nodes', { live: true });
      this.nodes = withDeviceNames(live, this.devices);
      this.content = this.view();
      this.render(this.content);
    } catch {
      // keep the cached view
    }
  }

  setSort(key) {
    if (this.sortKey === key) this.sortDir = this.sortDir === 'asc' ? 'desc' : 'asc';
    else [this.sortKey, this.sortDir] = [key, 'asc'];
    this.content = this.view();
    this.render(this.content);
  }

  view() {
    const wrap = el('div');
    wrap.append(el('h2', { textContent: tr('matter.title') }), this.addSection(), this.nodesSection(), this.takeoverSection());
    return wrap;
  }

  // --- add a device ---------------------------------------------------------

  addSection() {
    const sec = el('section', { attrs: { 'aria-labelledby': 'add-h' } });
    const input = el('input', { type: 'text', className: 'code-input', autocomplete: 'off', spellcheck: false, placeholder: '1234-567-8901', attrs: { inputmode: 'text', 'aria-describedby': 'add-help' } });
    this.codeInput = input;
    // The outcome of the last commissioning survives the re-render after it.
    const status = el('p', { role: 'status', className: this.addOutcome ? this.addOutcome.className : '', textContent: this.addOutcome ? this.addOutcome.text : '' });
    this.addOutcome = null;
    const add = button(tr('matter.add.button'), () =>
      guarded(add, status, async () => {
        const code = normalizeCode(input.value);
        if (!looksLikeCode(code)) {
          status.className = 'error';
          status.textContent = tr('matter.err.invalid_code');
          return;
        }
        status.textContent = tr('matter.add.running');
        let job = await call('commission', { code });
        const started = Date.now();
        while (job.state === 'running' && !this.gone && Date.now() - started < POLL_LIMIT_MS) {
          await sleep(POLL_MS);
          job = await call('commission_status');
        }
        if (job.state === 'done') {
          input.value = '';
          status.className = 'ok';
          status.textContent = tr('matter.add.done', { name: job.name || job.node_id });
          this.addOutcome = { className: 'ok', text: status.textContent };
          this.added = [...(this.added || []), job.name || job.node_id];
          await this.refresh();
        } else if (job.state === 'failed') {
          status.className = 'error';
          status.textContent = errorText({ code: job.error_code, message: job.error });
        } else {
          status.className = 'error';
          status.textContent = tr('matter.add.still_running');
        }
      })
    );
    add.className = 'primary';
    input.id = 'add-code';
    sec.append(
      el('h3', { id: 'add-h', textContent: tr('matter.add.title') }),
      el('label', { className: 'field', attrs: { for: 'add-code' } }, el('span', { textContent: tr('matter.add.code') })),
      el('div', { className: 'row' }, input, add),
      el('p', { id: 'add-help', className: 'meta', textContent: tr('matter.add.help') }),
      status
    );
    return sec;
  }

  // --- node list ------------------------------------------------------------

  nodesSection() {
    const sec = el('section', { attrs: { 'aria-labelledby': 'nodes-h' } });
    sec.append(el('h3', { id: 'nodes-h', textContent: tr('matter.nodes.title') }));
    if (this.nodes.length === 0) {
      sec.append(el('p', { className: 'meta', textContent: tr('matter.nodes.empty') }));
      return sec;
    }
    const head = el('tr');
    for (const c of COLUMNS) {
      const th = el('th', { attrs: { scope: 'col' } });
      if (c.sortable) {
        const active = this.sortKey === c.key;
        th.setAttribute('aria-sort', active ? (this.sortDir === 'asc' ? 'ascending' : 'descending') : 'none');
        th.append(button(`${tr(c.label)}${active ? (this.sortDir === 'asc' ? ' ▲' : ' ▼') : ''}`, () => this.setSort(c.key)));
      } else {
        th.textContent = tr(c.label);
      }
      head.append(th);
    }
    const body = el('tbody');
    for (const n of sortNodes(this.nodes, this.sortKey, this.sortDir)) body.append(...this.nodeRows(n));
    sec.append(el('div', { className: 'table-wrap' }, el('table', {}, el('thead', {}, head), body)));
    return sec;
  }

  nodeRows(n) {
    const row = el('tr');
    const detail = el('tr', { hidden: true });
    const detailCell = el('td', { attrs: { colspan: String(COLUMNS.length) } });
    detail.append(detailCell);
    const status = el('p', { role: 'status' });
    const fabrics = el('ul');
    for (const f of n.fabrics || []) {
      fabrics.append(el('li', { textContent: tr('matter.fabric', { label: f.label || tr('matter.fabric.unnamed'), vendor: f.vendor_id }) }));
    }
    const reach = el('span', { className: `badge ${n.reachable ? 'reachable' : 'unreachable'}`, textContent: n.reachable ? `✔ ${tr('matter.reachable.yes')}` : `✖ ${tr('matter.reachable.no')}` });
    const showDetail = (...nodes) => {
      detailCell.replaceChildren(...nodes, status);
      detail.hidden = false;
    };
    const share = button(tr('matter.share.button'), () =>
      guarded(share, status, async () => {
        showDetail();
        const w = await call('open_commissioning_window', { node_id: n.node_id });
        showDetail(
          el('p', { textContent: tr('matter.share.help') }),
          el('p', {}, el('span', { textContent: `${tr('matter.share.manual')}: ` }), el('span', { className: 'code', textContent: w.manual_code })),
          el('p', {}, el('span', { textContent: `${tr('matter.share.qr')}: ` }), el('span', { className: 'code', textContent: w.qr_code })),
          el('p', { className: 'meta', textContent: tr('matter.share.expires', { time: formatDateTime(Date.parse(w.expires_at)) }) })
        );
      })
    );
    const interview = button(tr('matter.interview.button'), () =>
      guarded(interview, status, async () => {
        showDetail();
        await call('interview', { node_id: n.node_id });
        await this.refresh();
      })
    );
    // Raw data: everything the controller read from the node, for diagnosis.
    const raw = button(tr('matter.raw.button'), () =>
      guarded(raw, status, async () => {
        showDetail();
        const d = await call('node_details', { node_id: n.node_id });
        const close = button(tr('matter.raw.close'), () => {
          detail.hidden = true;
        });
        showDetail(el('p', { className: 'meta', textContent: tr('matter.raw.help') }), el('pre', { className: 'raw', textContent: JSON.stringify(d, null, 2) }), close);
      })
    );
    const remove = button(tr('matter.remove.button'), () => {
      const yes = button(tr('matter.remove.yes'), () =>
        guarded(yes, status, async () => {
          await call('decommission', { node_id: n.node_id });
          await this.refresh();
        })
      );
      const no = button(tr('matter.remove.no'), () => {
        detail.hidden = true;
      });
      showDetail(el('p', { textContent: tr('matter.remove.confirm', { name: n.name }) }), el('div', { className: 'row' }, yes, no));
    });
    row.append(
      el('td', { textContent: n.name }),
      el('td', { textContent: [n.vendor, n.product].filter(Boolean).join(' · ') }),
      el('td', { textContent: n.serial || '–' }),
      el('td', {}, reach),
      el('td', {}, fabrics),
      el('td', {}, el('div', { className: 'row' }, share, interview, raw, remove))
    );
    return [row, detail];
  }

  // --- takeover assistant -----------------------------------------------------

  takeoverSection() {
    const sec = el('section', { attrs: { 'aria-labelledby': 'takeover-h' } });
    sec.append(el('h3', { id: 'takeover-h', textContent: tr('matter.takeover.title') }), el('p', { textContent: tr('matter.takeover.help') }));
    if (this.candidates.length === 0) {
      sec.append(el('p', { className: 'meta', textContent: tr('matter.takeover.none') }));
      return sec;
    }
    const list = el('ul');
    for (const c of this.candidates) {
      const go = button(tr('matter.takeover.enter_code'), () => {
        this.codeInput.focus();
        this.codeInput.scrollIntoView({ block: 'center' });
      });
      const what = [c.manufacturer, c.model].filter(Boolean).join(' ');
      list.append(el('li', {}, el('div', { className: 'row' }, el('span', { textContent: c.name }), el('span', { className: 'meta', textContent: `${what} · ${tr('matter.col.serial')} ${c.serial}` }), go)));
    }
    sec.append(list, el('p', { className: 'meta', textContent: tr('matter.takeover.note') }));
    return sec;
  }
}

if (!customElements.get('matter-page')) customElements.define('matter-page', MatterPage);

/**
 * matter-pair-page: only the pairing (opened in the "Gerät hinzufügen"
 * dialog): the code field, then the devices added in this dialog.
 */
class MatterPairPage extends MatterPage {
  async refresh() {
    const added = this.added || [];
    const list = el('section', { attrs: { 'aria-labelledby': 'added-h' } },
      el('h3', { id: 'added-h', textContent: tr('matter.pair.added') }),
      added.length === 0
        ? el('p', { className: 'meta', textContent: tr('matter.pair.none_yet') })
        : el('ul', {}, ...added.map((name) => el('li', { textContent: name }))));
    this.render(this.addSection(), list);
  }
}

if (!customElements.get('matter-pair-page')) customElements.define('matter-pair-page', MatterPairPage);
