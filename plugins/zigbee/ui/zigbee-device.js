// zigbee-device-page: one device (ieee from location.search): status, rename,
// settings form generated from get_settings, firmware, settings history.
import {
  baseStyle, button, call, el, errorText, formatDateTime, formatLastSeen, guarded, link, loadTexts, manageNotice,
  otaBadge, otaReasonText, pageLink, parseLastSeen, signalClass, tr, trOpt
} from './shared.js';

const POLL_MS = 2000;

class ZigbeeDevicePage extends HTMLElement {
  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    this.ieee = (new URLSearchParams(location.search).get('ieee') || '').trim();
    await loadTexts();
    if (!this.ieee) {
      this.render(el('p', { textContent: tr('zigbee.device.no_ieee') }), link(tr('zigbee.device.back'), pageLink('overview')));
      return;
    }
    await this.refresh();
  }

  disconnectedCallback() {
    clearTimeout(this.pollTimer);
    this.gone = true;
  }

  render(...nodes) {
    this.shadowRoot.replaceChildren(el('style', { textContent: baseStyle + '.values { white-space: pre-wrap; font-family: monospace; font-size: .85rem; }' }), ...nodes);
  }

  async refresh() {
    this.render(el('p', { textContent: tr('zigbee.loading') }));
    try {
      const [devices, coordinator] = await Promise.all([call('list_devices'), call('coordinator')]);
      this.device = devices.find((d) => d.ieee === this.ieee);
      this.canManage = coordinator.level === 'manage';
      if (!this.device) {
        this.render(el('p', { className: 'error', role: 'alert', textContent: tr('zigbee.device.not_found') }), link(tr('zigbee.device.back'), pageLink('overview')));
        return;
      }
      const [settings, ota, backups] = await Promise.all([
        call('get_settings', { ieee: this.ieee }),
        call('ota_status', { ieee: this.ieee }),
        call('settings_backups', { ieee: this.ieee }).catch(() => null)
      ]);
      this.fields = settings.fields || [];
      this.ota = ota;
      this.backups = backups;
      this.render(this.view());
      if (ota.state === 'updating') this.pollOTA();
    } catch (e) {
      this.render(el('p', { className: 'error', role: 'alert', textContent: `${tr('zigbee.error')}: ${errorText(e)}` }));
    }
  }

  view() {
    const d = this.device;
    return el('div', {},
      link(`← ${tr('zigbee.device.back')}`, pageLink('overview')),
      el('h2', { textContent: d.name }),
      this.canManage ? '' : manageNotice(),
      this.infoSection(),
      this.canManage ? this.renameSection() : '',
      this.settingsSection(),
      (this.firmwareEl = this.firmwareSection()),
      this.historySection(),
      this.canManage ? this.actionsSection() : '');
  }

  kv(label, value) {
    return el('div', {}, el('span', { className: 'meta', textContent: `${label}: ` }), value);
  }

  infoSection() {
    const d = this.device;
    const cls = signalClass(d.linkquality);
    const signal = `${tr(`zigbee.signal.${cls}`)}${typeof d.linkquality === 'number' ? ` (${Math.round(d.linkquality)}/255)` : ''}`;
    const sec = el('section', {}, el('h3', { textContent: tr('zigbee.device.status') }));
    sec.append(
      this.kv(tr('zigbee.device.ieee'), d.ieee),
      this.kv(tr('zigbee.device.model'), [d.vendor, d.model].filter(Boolean).join(' ') || tr('zigbee.value.unknown')),
      this.kv(tr('zigbee.device.type'), trOpt(`zigbee.type.${d.type}`) || d.type || tr('zigbee.value.unknown')),
      this.kv(tr('zigbee.device.power_source'), d.power_source || tr('zigbee.value.unknown')),
      this.kv(tr('zigbee.overview.col.signal'), signal),
      this.kv(tr('zigbee.overview.col.battery'), typeof d.battery === 'number' ? `${Math.round(d.battery)} %` : tr('zigbee.value.none')),
      this.kv(tr('zigbee.overview.col.last_seen'), parseLastSeen(d.last_seen) === null ? tr('zigbee.value.unknown') : formatLastSeen(d.last_seen)),
      this.kv(tr('zigbee.device.interview'), trOpt(`zigbee.interview.${d.interview}`) || d.interview || ''));
    return sec;
  }

  renameSection() {
    const input = el('input', { value: this.device.name, required: true, maxLength: 64, id: 'rename' });
    const status = el('p', { role: 'status' });
    const save = el('button', { type: 'submit', textContent: tr('zigbee.device.rename') });
    const form = el('form', {}, el('label', { className: 'field', htmlFor: 'rename' }, tr('zigbee.device.name'), input), save);
    form.addEventListener('submit', (ev) => {
      ev.preventDefault();
      guarded(save, status, async () => {
        const res = await call('rename', { ieee: this.ieee, name: input.value.trim() });
        status.className = 'ok';
        status.textContent = tr('zigbee.device.renamed');
        if (res && res.warning === 'ha_affected') status.append(el('div', { className: 'notice', textContent: tr('zigbee.device.ha_affected') }));
        this.device = { ...this.device, name: input.value.trim() };
      });
    });
    return el('section', {}, el('h3', { textContent: tr('zigbee.device.rename') }), form, status);
  }

  // --- settings ---

  settingsSection() {
    const sec = el('section', {}, el('h3', { textContent: tr('zigbee.settings.title') }));
    if (this.fields.length === 0) {
      sec.append(el('p', { className: 'meta', textContent: tr('zigbee.settings.none') }));
      return sec;
    }
    const inputs = new Map();
    const form = el('form', {});
    for (const f of this.fields) {
      const { node, read } = this.fieldInput(f);
      inputs.set(f.property, { f, read });
      form.append(node);
    }
    const status = el('p', { role: 'status' });
    if (this.canManage) {
      const save = el('button', { type: 'submit', textContent: tr('zigbee.settings.save') });
      form.append(save);
      form.addEventListener('submit', (ev) => {
        ev.preventDefault();
        guarded(save, status, async () => {
          const values = {};
          for (const [prop, { f, read }] of inputs) {
            const v = read();
            if (v !== undefined && !sameValue(v, f.value)) values[prop] = v;
          }
          if (Object.keys(values).length === 0) {
            status.textContent = tr('zigbee.settings.unchanged');
            return;
          }
          await call('set_settings', { ieee: this.ieee, values });
          status.className = 'ok';
          status.textContent = tr('zigbee.settings.saved');
        });
      });
    } else {
      for (const i of form.querySelectorAll('input, select')) i.disabled = true;
    }
    sec.append(form, status);
    return sec;
  }

  /** One form control per field type; read() returns the value to send (undefined: not set). */
  fieldInput(f) {
    const id = `f-${f.property}`;
    const label = f.unit ? `${f.label} (${f.unit})` : f.label;
    const wrap = (control) => el('label', { className: 'field', htmlFor: id }, label, control);
    if (f.type === 'numeric') {
      const input = el('input', { type: 'number', id, value: f.value ?? '' });
      if (f.min != null) input.min = f.min;
      if (f.max != null) input.max = f.max;
      input.step = f.step != null ? f.step : 'any';
      return { node: wrap(input), read: () => (input.value === '' ? undefined : Number(input.value)) };
    }
    if (f.type === 'enum') {
      const select = el('select', { id });
      const values = f.values || [];
      if (!values.some((v) => sameValue(v, f.value))) select.append(el('option', { value: '', textContent: tr('zigbee.value.unknown') }));
      values.forEach((v, i) => select.append(el('option', { value: String(i), selected: sameValue(v, f.value), textContent: String(v) })));
      return { node: wrap(select), read: () => (select.value === '' ? undefined : values[Number(select.value)]) };
    }
    if (f.type === 'binary') {
      const [on, off] = f.values || [true, false];
      const input = el('input', { type: 'checkbox', id, checked: f.value === true || sameValue(f.value, on) });
      const node = el('label', { className: 'row', htmlFor: id }, input, label);
      return { node, read: () => (input.checked ? on : off) };
    }
    const input = el('input', { type: 'text', id, value: f.value ?? '' });
    return { node: wrap(input), read: () => input.value };
  }

  // --- firmware ---

  /** Re-renders only the firmware section (polling must not reset the settings form being edited). */
  renderFirmware() {
    const n = this.firmwareSection();
    if (this.firmwareEl && this.firmwareEl.isConnected) this.firmwareEl.replaceWith(n);
    this.firmwareEl = n;
  }

  firmwareSection() {
    const o = this.ota;
    const sec = el('section', {}, el('h3', { textContent: tr('zigbee.ota.title') }));
    sec.append(el('div', {}, otaBadge(o)));
    if (o.state === 'failed') {
      sec.append(el('p', { className: 'error', role: 'alert', textContent: `${tr('zigbee.ota.failed_reason')}: ${otaReasonText(o.reason) || tr('zigbee.value.unknown')}` }));
    }
    if (o.at) sec.append(el('p', { className: 'meta', textContent: `${tr('zigbee.ota.checked')}: ${formatDateTime(Date.parse(o.at)) || o.at}` }));
    if (typeof o.progress === 'number' && o.state === 'updating') {
      sec.append(el('progress', { max: 100, value: o.progress, attrs: { 'aria-label': tr('zigbee.ota.state.updating') } }));
    }
    const status = el('p', { role: 'status' });
    if (this.canManage && o.state !== 'not_supported' && o.state !== 'updating') {
      const row = el('div', { className: 'row' });
      const check = button(tr('zigbee.ota.check'), () =>
        guarded(check, status, async () => {
          this.ota = await call('ota_check', { ieee: this.ieee });
          this.renderFirmware();
        }));
      row.append(check);
      if (o.state === 'available') {
        const upd = button(tr('zigbee.ota.update'), () =>
          guarded(upd, status, async () => {
            this.ota = await call('ota_update', { ieee: this.ieee });
            this.renderFirmware();
            this.pollOTA();
          }));
        row.append(upd);
      }
      sec.append(row);
    }
    if (o.state === 'not_supported') sec.append(el('p', { className: 'meta', textContent: tr('zigbee.ota.not_supported_hint') }));
    sec.append(status);
    return sec;
  }

  pollOTA() {
    clearTimeout(this.pollTimer);
    this.pollTimer = setTimeout(async () => {
      if (this.gone) return;
      try {
        this.ota = await call('ota_status', { ieee: this.ieee });
        this.renderFirmware();
        if (this.ota.state === 'updating') this.pollOTA();
      } catch {
        this.pollOTA();
      }
    }, POLL_MS);
  }

  // --- settings history ---

  historySection() {
    const b = this.backups;
    const sec = el('section', {}, el('h3', { textContent: tr('zigbee.history.title') }));
    if (!b) {
      sec.append(el('p', { className: 'meta', textContent: tr('zigbee.history.unavailable') }));
      return sec;
    }
    const status = el('p', { role: 'status' });
    if (b.pending_restore && this.canManage) {
      const ask = el('div', { className: 'notice' }, el('p', { textContent: tr('zigbee.history.pending') }));
      const go = button(tr('zigbee.history.restore_latest'), () => this.restore(go, status));
      ask.append(go);
      sec.append(ask);
    }
    const last = b.last_result;
    if (last) {
      const parts = [`${tr('zigbee.history.last_result')} (${formatDateTime(Date.parse(last.at)) || last.at})`];
      const box = el('div', { className: 'box' }, el('strong', { textContent: parts[0] }));
      if (last.not_attempted) box.append(el('p', { className: 'error', textContent: `${tr('zigbee.history.not_attempted')}: ${last.not_attempted}` }));
      if ((last.restored || []).length) box.append(el('p', { className: 'ok', textContent: `✔ ${tr('zigbee.history.restored')}: ${last.restored.join(', ')}` }));
      for (const r of last.rejected || []) box.append(el('p', { className: 'error', textContent: `✖ ${r.property}: ${r.error}` }));
      sec.append(box);
    }
    const history = b.history || [];
    if (history.length === 0) sec.append(el('p', { className: 'meta', textContent: tr('zigbee.history.empty') }));
    for (const entry of history) { // newest first, as the plugin keeps them
      const when = formatDateTime(Date.parse(entry.at)) || entry.at;
      const count = Object.keys(entry.values || {}).length;
      const values = el('div', { className: 'values', textContent: Object.entries(entry.values || {}).map(([k, v]) => `${k}: ${JSON.stringify(v)}`).join('\n') });
      const row = el('details', {}, el('summary', { textContent: `${when} – ${tr('zigbee.history.values', { count })}` }), values);
      if (this.canManage) {
        const restore = button(tr('zigbee.history.restore'), () => this.restore(restore, status, entry.at));
        row.append(restore);
      }
      sec.append(row);
    }
    sec.append(status);
    return sec;
  }

  restore(btn, status, at) {
    return guarded(btn, status, async () => {
      const res = await call('restore_settings', at ? { ieee: this.ieee, at } : { ieee: this.ieee });
      const bad = (res.rejected || []).length;
      status.className = bad ? 'error' : 'ok';
      status.textContent = tr('zigbee.history.restore_done', { ok: (res.restored || []).length, bad });
      this.backups = await call('settings_backups', { ieee: this.ieee }).catch(() => this.backups);
    });
  }

  // --- reconfigure, remove ---

  actionsSection() {
    const sec = el('section', {}, el('h3', { textContent: tr('zigbee.device.maintenance') }));
    const status = el('p', { role: 'status' });
    const row = el('div', { className: 'row' });
    const reconf = button(tr('zigbee.device.reconfigure'), () =>
      guarded(reconf, status, async () => {
        await call('reconfigure', { ieee: this.ieee });
        status.className = 'ok';
        status.textContent = tr('zigbee.device.reconfigured');
      }));
    const interview = button(tr('zigbee.device.interview_again'), () =>
      guarded(interview, status, async () => {
        await call('interview', { ieee: this.ieee });
        status.className = 'ok';
        status.textContent = tr('zigbee.device.interview_started');
      }));
    const remove = button(tr('zigbee.device.remove'), () => this.confirmRemove(sec, row, status));
    row.append(reconf, interview, remove);
    sec.append(row, status);
    return sec;
  }

  confirmRemove(sec, row, status) {
    row.hidden = true;
    const force = el('input', { type: 'checkbox', id: 'force' });
    const yes = el('button', { type: 'button', textContent: tr('zigbee.device.remove_confirm_yes') });
    const no = button(tr('zigbee.cancel'), () => {
      box.remove();
      row.hidden = false;
    });
    const box = el('div', { className: 'notice', role: 'alertdialog', attrs: { 'aria-label': tr('zigbee.device.remove') } },
      el('p', { textContent: tr('zigbee.device.remove_confirm', { name: this.device.name }) }),
      el('label', { className: 'row', htmlFor: 'force' }, force, tr('zigbee.device.remove_force')),
      el('div', { className: 'row' }, yes, no));
    yes.addEventListener('click', () =>
      guarded(yes, status, async () => {
        await call('remove', { ieee: this.ieee, force: force.checked });
        this.render(el('p', { className: 'ok', role: 'status', textContent: tr('zigbee.device.removed') }), link(tr('zigbee.device.back'), pageLink('overview')));
      }));
    sec.append(box);
  }
}

function sameValue(a, b) {
  return a === b || (a != null && b != null && typeof a !== 'object' && typeof b !== 'object' && String(a) === String(b));
}

if (!customElements.get('zigbee-device-page')) customElements.define('zigbee-device-page', ZigbeeDevicePage);
