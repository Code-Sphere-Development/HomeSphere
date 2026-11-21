// zigbee-overview-page: all Zigbee devices, the coordinator, entry points to
// pairing and the network map.
import {
  baseStyle, button, call, downloadBase64, el, errorText, formatLastSeen, guarded,
  link, loadTexts, manageNotice, otaBadge, pageLink, signalClass, sortDevices, tr
} from './shared.js';

const BACKUP_POLL_MS = 1000;
const BACKUP_POLLS = 90;

const COLUMNS = [
  { key: 'name', label: 'zigbee.overview.col.name' },
  { key: 'signal', label: 'zigbee.overview.col.signal' },
  { key: 'battery', label: 'zigbee.overview.col.battery' },
  { key: 'last_seen', label: 'zigbee.overview.col.last_seen' },
  { key: 'firmware', label: 'zigbee.overview.col.firmware' }
];

class ZigbeeOverviewPage extends HTMLElement {
  sortKey = 'name';
  sortDir = 'asc';

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
  }

  render(...nodes) {
    this.shadowRoot.replaceChildren(el('style', { textContent: baseStyle }), ...nodes);
  }

  async refresh() {
    this.render(el('p', { textContent: tr('zigbee.loading') }));
    try {
      const [devices, coordinator, ota] = await Promise.all([call('list_devices'), call('coordinator'), call('ota_status')]);
      this.devices = devices;
      this.coordinator = coordinator;
      this.ota = Object.fromEntries((ota || []).map((o) => [o.ieee, o]));
      this.render(this.view());
    } catch (e) {
      this.render(el('p', { className: 'error', role: 'alert', textContent: `${tr('zigbee.error')}: ${errorText(e)}` }));
    }
  }

  setSort(key) {
    if (this.sortKey === key) this.sortDir = this.sortDir === 'asc' ? 'desc' : 'asc';
    else [this.sortKey, this.sortDir] = [key, 'asc'];
    this.render(this.view());
  }

  view() {
    const canManage = this.coordinator.level === 'manage';
    const head = el('div', { className: 'row' }, el('h2', { textContent: tr('zigbee.overview.title') }));
    const actions = el('div', { className: 'row' });
    const status = el('p', { role: 'status' });
    if (canManage) actions.append(link(tr('zigbee.overview.pair'), pageLink('pair')));
    actions.append(link(tr('zigbee.overview.map'), pageLink('map')));
    if (canManage) {
      const backup = button(tr('zigbee.overview.backup'), () =>
        guarded(backup, status, async () => {
          // Zigbee2MQTT may need longer than an action may take: start, then poll.
          await call('coordinator_backup_start');
          status.textContent = tr('zigbee.overview.backup_running');
          let b = { state: 'running' };
          for (let i = 0; i < BACKUP_POLLS && b.state === 'running'; i++) {
            await new Promise((r) => setTimeout(r, BACKUP_POLL_MS));
            b = await call('coordinator_backup');
          }
          status.textContent = '';
          if (b.state === 'running') throw new Error(tr('zigbee.overview.backup_timeout'));
          if (b.state !== 'done') throw new Error(b.error || tr('zigbee.value.unknown'));
          downloadBase64(b.filename, b.base64);
        }));
      actions.append(backup);
    }
    const refresh = button(tr('zigbee.refresh'), () => this.refresh());
    actions.append(refresh);
    return el('div', {}, head, canManage ? '' : manageNotice(), this.coordinatorBox(), actions, status, this.table());
  }

  coordinatorBox() {
    const c = this.coordinator;
    const rows = [
      ['zigbee.coordinator.type', c.type],
      ['zigbee.coordinator.ieee', c.ieee],
      ['zigbee.coordinator.firmware', c.firmware],
      ['zigbee.coordinator.channel', c.channel],
      ['zigbee.coordinator.pan_id', c.pan_id]
    ].filter(([, v]) => v !== '' && v !== 0 && v !== undefined && v !== null);
    const box = el('section', { attrs: { 'aria-label': tr('zigbee.coordinator.title') } }, el('h3', { textContent: tr('zigbee.coordinator.title') }));
    if (rows.length === 0) box.append(el('p', { className: 'meta', textContent: tr('zigbee.coordinator.unknown') }));
    for (const [k, v] of rows) box.append(el('div', {}, el('span', { className: 'meta', textContent: `${tr(k)}: ` }), String(v)));
    return box;
  }

  table() {
    if (this.devices.length === 0) return el('p', { className: 'meta', textContent: tr('zigbee.overview.empty') });
    const tr_ = el('tr');
    for (const col of COLUMNS) {
      const active = this.sortKey === col.key;
      const arrow = active ? (this.sortDir === 'asc' ? ' ▲' : ' ▼') : '';
      const b = button(tr(col.label) + arrow, () => this.setSort(col.key), { title: tr('zigbee.overview.sort_by', { column: tr(col.label) }) });
      tr_.append(el('th', { scope: 'col', attrs: { 'aria-sort': active ? (this.sortDir === 'asc' ? 'ascending' : 'descending') : 'none' } }, b));
    }
    const body = el('tbody');
    for (const d of sortDevices(this.devices, this.sortKey, this.sortDir, this.ota)) {
      body.append(el('tr', {},
        el('td', {}, link(d.name, pageLink('device', { ieee: d.ieee })), d.interview && d.interview !== 'SUCCESSFUL' ? el('span', { className: 'meta', textContent: ` (${tr('zigbee.interview.' + d.interview)})` }) : ''),
        el('td', { textContent: this.signalText(d) }),
        el('td', { textContent: typeof d.battery === 'number' ? `${Math.round(d.battery)} %` : '–' }),
        el('td', { textContent: formatLastSeen(d.last_seen) }),
        el('td', {}, otaBadge(this.ota[d.ieee]))));
    }
    return el('div', { className: 'table-wrap' }, el('table', { attrs: { 'aria-label': tr('zigbee.overview.title') } }, el('thead', {}, tr_), body));
  }

  signalText(d) {
    const cls = signalClass(d.linkquality);
    const value = typeof d.linkquality === 'number' ? ` (${Math.round(d.linkquality)})` : '';
    return `${tr(`zigbee.signal.${cls}`)}${value}`;
  }
}

if (!customElements.get('zigbee-overview-page')) customElements.define('zigbee-overview-page', ZigbeeOverviewPage);
