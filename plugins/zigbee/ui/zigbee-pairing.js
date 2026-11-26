// zigbee-pairing-page: guided pairing in three steps: choose the vendor (hint
// how to put the device into pairing mode), wait for it to join (countdown,
// stages), name it and give it a room.
import { PAIRING_VENDORS, vendorById } from './pairing-hints.js';
import {
  PLUGIN_ID, baseStyle, button, call, el, errorText, guarded, link, loadTexts, manageNotice, normalizeIEEE, pageLink, tr
} from './shared.js';

// The network stays open for 5 minutes. Zigbee allows at most 254 s per
// permit_join, so the page renews it shortly before each window ends.
const JOIN_TOTAL_SECONDS = 300;
const PERMIT_CHUNK_SECONDS = 240;
const RENEW_BELOW_SECONDS = 20;
const POLL_MS = 1000;
const FIND_TRIES = 10; // the core learns of a new device a moment after it joined
const STAGE_ICON = { joined: '⟳', interviewing: '⟳', done: '✔', failed: '✖' };

async function coreRequest(method, path, body) {
  const init = { method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  const res = await fetch(`/api/v1${path}`, init);
  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      message = (await res.json()).error.message || message;
    } catch {
      // not a JSON error body
    }
    throw new Error(message);
  }
  return res.status === 204 ? undefined : res.json();
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/** The core device behind a Zigbee IEEE address (by its identifier), or null. */
async function findCoreDevice(ieee) {
  const want = normalizeIEEE(ieee);
  for (let i = 0; i < FIND_TRIES; i++) {
    const { devices } = await coreRequest('GET', '/admin/devices');
    const hit = devices.find((d) =>
      (d.sources || []).some((s) => s.plugin_id === PLUGIN_ID && s.identifiers.some((id) => id.kind === 'ieee' && id.value === want)));
    if (hit) return hit;
    await sleep(POLL_MS);
  }
  return null;
}

class ZigbeePairingPage extends HTMLElement {
  vendor = 'other';

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    try {
      this.canManage = (await call('coordinator')).level === 'manage';
    } catch (e) {
      this.render(el('p', { className: 'error', role: 'alert', textContent: `${tr('zigbee.error')}: ${errorText(e)}` }));
      return;
    }
    this.render(this.canManage ? this.stepVendor() : manageNotice());
  }

  disconnectedCallback() {
    this.stopPolling();
  }

  render(...nodes) {
    this.shadowRoot.replaceChildren(el('style', { textContent: baseStyle }), el('h2', { textContent: tr('zigbee.pair.title') }), ...nodes);
  }

  stepHeader(n) {
    return el('p', { className: 'meta', textContent: tr('zigbee.pair.step', { n, total: 3 }) });
  }

  // --- step 1: vendor and hint ---

  stepVendor() {
    const select = el('select', { id: 'vendor' });
    for (const v of PAIRING_VENDORS) select.append(el('option', { value: v.id, selected: v.id === this.vendor, textContent: tr(v.labelKey) }));
    const hint = el('p', { className: 'box', role: 'note', textContent: tr(vendorById(this.vendor).hintKey) });
    select.addEventListener('change', () => {
      this.vendor = select.value;
      hint.textContent = tr(vendorById(this.vendor).hintKey);
    });
    const status = el('p', { role: 'status' });
    const start = button(tr('zigbee.pair.start'), () =>
      guarded(start, status, async () => {
        await call('permit_join', { seconds: PERMIT_CHUNK_SECONDS });
        this.deadline = Date.now() + JOIN_TOTAL_SECONDS * 1000;
        this.render(this.stepWait());
        this.startPolling();
      }));
    start.className = 'primary';
    return el('div', {}, this.stepHeader(1),
      el('label', { className: 'field', htmlFor: 'vendor' }, tr('zigbee.pair.vendor'), select), hint,
      el('p', { className: 'meta', textContent: tr('zigbee.pair.start_hint', { minutes: JOIN_TOTAL_SECONDS / 60 }) }), start, status);
  }

  // --- step 2: wait for the device ---

  stepWait() {
    this.countdown = el('p', { role: 'timer', className: 'box' });
    this.list = el('div', { attrs: { 'aria-live': 'polite' } });
    this.waitStatus = el('p', { role: 'status' });
    const stop = button(tr('zigbee.pair.stop'), () =>
      guarded(stop, this.waitStatus, async () => {
        this.stopPolling();
        await call('stop_join');
        this.render(this.stepVendor());
      }));
    this.updateCountdown(JOIN_TOTAL_SECONDS);
    return el('div', {}, this.stepHeader(2), el('p', { textContent: tr('zigbee.pair.waiting') }), this.countdown, this.list, stop, this.waitStatus);
  }

  updateCountdown(remaining) {
    const mmss = `${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, '0')}`;
    this.countdown.textContent = remaining > 0 ? tr('zigbee.pair.countdown', { time: mmss }) : tr('zigbee.pair.closed');
  }

  /** Seconds until the 5 minutes are over (0 when closed). */
  secondsLeft() {
    return Math.max(0, Math.ceil((this.deadline - Date.now()) / 1000));
  }

  startPolling() {
    this.stopPolling();
    this.polling = true;
    const tick = async () => {
      if (!this.polling) return;
      try {
        const s = await call('pairing_status');
        if (!this.polling) return;
        const left = this.secondsLeft();
        // Renew the Zigbee window until the 5 minutes are over.
        if (left > s.remaining && s.remaining < RENEW_BELOW_SECONDS) {
          await call('permit_join', { seconds: Math.min(PERMIT_CHUNK_SECONDS, left) });
        }
        this.updateCountdown(left);
        this.showJoined(s.joined || []);
      } catch (e) {
        if (this.polling) {
          this.waitStatus.className = 'error';
          this.waitStatus.textContent = errorText(e);
        }
      }
      if (this.polling) this.pollTimer = setTimeout(tick, POLL_MS);
    };
    tick();
  }

  stopPolling() {
    this.polling = false;
    clearTimeout(this.pollTimer);
  }

  showJoined(joined) {
    const rows = [...joined].sort((a, b) => String(a.name || a.ieee).toLowerCase().localeCompare(String(b.name || b.ieee).toLowerCase()));
    this.list.replaceChildren(...rows.map((j) => this.joinedRow(j)));
  }

  joinedRow(j) {
    const stage = j.stage || 'joined';
    const row = el('div', { className: 'box' },
      el('strong', { textContent: j.name || j.ieee }), ' ',
      el('span', { className: 'meta', textContent: [j.model, j.ieee].filter(Boolean).join(' · ') }),
      el('div', { textContent: `${STAGE_ICON[stage] || '⟳'} ${tr(`zigbee.pair.stage.${stage}`)}` }));
    if (j.known) {
      row.append(el('p', { className: 'notice', textContent: j.pending_restore ? tr('zigbee.pair.known_pending') : tr('zigbee.pair.known') }));
      if (j.pending_restore) {
        const status = el('span', { role: 'status' });
        const restore = button(tr('zigbee.history.restore_latest'), () =>
          guarded(restore, status, async () => {
            await call('restore_settings', { ieee: j.ieee });
            status.className = 'ok';
            status.textContent = tr('zigbee.pair.restored');
          }));
        row.append(restore, status);
      }
    }
    if (stage === 'failed') {
      const status = el('span', { role: 'status' });
      const again = button(tr('zigbee.device.interview_again'), () => guarded(again, status, () => call('interview', { ieee: j.ieee })));
      row.append(el('p', { className: 'error', textContent: tr('zigbee.pair.failed_hint') }), again, status);
    }
    if (stage === 'done') {
      row.append(button(tr('zigbee.pair.continue'), () => {
        this.stopPolling();
        this.render(this.stepName(j));
      }));
    }
    return row;
  }

  // --- step 3: name and room ---

  stepName(j) {
    const name = el('input', { id: 'name', value: j.name || '', required: true, maxLength: 128 }); // the plugin allows 128 characters
    const area = el('select', { id: 'area' }, el('option', { value: '', textContent: tr('zigbee.pair.no_area') }));
    const status = el('p', { role: 'status' });
    coreRequest('GET', '/admin/areas')
      .then(({ areas }) => {
        for (const a of [...areas].sort((x, y) => x.name.toLowerCase().localeCompare(y.name.toLowerCase()))) {
          area.append(el('option', { value: a.id, textContent: a.name }));
        }
      })
      .catch((e) => {
        status.className = 'error';
        status.textContent = e.message;
      });
    const save = el('button', { type: 'submit', textContent: tr('zigbee.pair.finish') });
    const form = el('form', {},
      el('label', { className: 'field', htmlFor: 'name' }, tr('zigbee.device.name'), name),
      el('label', { className: 'field', htmlFor: 'area' }, tr('zigbee.pair.area'), area), save);
    form.addEventListener('submit', (ev) => {
      ev.preventDefault();
      guarded(save, status, () => this.finish(j, name.value.trim(), area.value, status));
    });
    return el('div', {}, this.stepHeader(3), form, status);
  }

  async finish(j, name, areaId, status) {
    const renamed = name && name !== j.name;
    if (renamed) await call('rename', { ieee: j.ieee, name });
    // The core keeps the name a device had when it appeared: set the new
    // name there too, with the room.
    const patch = {};
    if (renamed) patch.name = name;
    if (areaId) patch.area_id = areaId;
    let areaWarning = false;
    if (Object.keys(patch).length > 0) {
      if (areaId) status.textContent = tr('zigbee.pair.assigning');
      const core = await findCoreDevice(j.ieee);
      if (core) await coreRequest('PATCH', `/admin/devices/${encodeURIComponent(core.id)}`, patch);
      else areaWarning = Boolean(areaId);
    }
    try {
      await call('stop_join');
    } catch {
      // the window closes by itself
    }
    this.render(this.stepDone(j, name || j.name, areaWarning));
  }

  stepDone(j, name, areaWarning) {
    return el('div', {},
      el('p', { className: 'ok', role: 'status', textContent: tr('zigbee.pair.done', { name }) }),
      areaWarning ? el('p', { className: 'notice', textContent: tr('zigbee.pair.area_missing') }) : '',
      el('div', { className: 'row' },
        link(tr('zigbee.pair.open_device'), pageLink('device', { ieee: j.ieee })),
        link(tr('zigbee.overview.title'), pageLink('overview')),
        button(tr('zigbee.pair.another'), () => this.render(this.stepVendor()))));
  }
}

if (!customElements.get('zigbee-pairing-page')) customElements.define('zigbee-pairing-page', ZigbeePairingPage);
