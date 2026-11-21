// sim-control-page: control panel of the simulator plugin. Plain web
// component, no framework. It talks to the core only through
// window.smarthome.pluginAction(pluginId, action, payload); texts come from
// window.smarthome.t(key) (the plugin's i18n/*.json), falling back to the key.
const PLUGIN_ID = 'simulator';

const tr = (key) => {
  const t = window.smarthome && window.smarthome.t;
  return (typeof t === 'function' && t(key)) || key;
};
const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload);

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

class SimControlPage extends HTMLElement {
  connectedCallback() {
    this.attachShadow({ mode: 'open' });
    this.refresh();
  }

  async refresh() {
    this.render(el('p', { textContent: tr('sim.control.loading') }));
    try {
      this.data = await call('list_devices', {});
      this.render(this.view());
    } catch (e) {
      this.render(this.errorNote(e));
    }
  }

  errorNote(e) {
    return el('p', { className: 'error', role: 'alert', textContent: `${tr('sim.control.error')}: ${e && e.message ? e.message : e}` });
  }

  render(...nodes) {
    const style = el('style', {
      textContent: `
        :host { display: block; padding: 1rem; font-family: inherit; }
        section { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
        h3 { margin: 0 0 .5rem; font-size: 1rem; }
        .cap { display: grid; gap: .4rem; border-top: 1px solid var(--color-border, #8883); padding-block: .6rem; }
        .cap:first-of-type { border-top: 0; }
        .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
        textarea { width: 100%; box-sizing: border-box; font-family: monospace; min-height: 3.5rem; }
        .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
        .error { color: var(--color-problem, #c00); }
        .ok { color: var(--color-accent, #080); }
      `,
    });
    this.shadowRoot.replaceChildren(style, ...nodes);
  }

  view() {
    const modeSelect = el('select');
    for (const m of ['none', 'no_confirm', 'unavailable']) {
      modeSelect.append(el('option', { value: m, selected: m === this.data.failure_mode, textContent: tr(`sim.control.mode.${m}`) }));
    }
    const status = el('p', { role: 'status' });
    modeSelect.addEventListener('change', async () => {
      try {
        await call('set_failure_mode', { mode: modeSelect.value });
        await this.refresh();
      } catch (e) {
        status.replaceWith(this.errorNote(e));
      }
    });
    const refresh = el('button', { type: 'button', textContent: tr('sim.control.refresh') });
    refresh.addEventListener('click', () => this.refresh());

    const top = el('div', { className: 'row' },
      el('label', {}, `${tr('sim.control.failure_mode')} `, modeSelect), refresh);
    return el('div', {}, el('h2', { textContent: tr('sim.control.title') }), top, status,
      ...this.data.devices.map((d) => this.deviceView(d)));
  }

  deviceView(device) {
    return el('section', {}, el('h3', { textContent: device.name }), el('div', { className: 'meta', textContent: device.id }),
      ...device.capabilities.map((c) => this.capView(c)));
  }

  capView(cap) {
    const avail = el('select', { ariaLabel: tr('sim.control.availability') });
    for (const a of ['available', 'unavailable', 'unknown']) {
      avail.append(el('option', { value: a, selected: a === cap.availability, textContent: tr(`sim.control.availability.${a}`) }));
    }
    const state = el('textarea', { ariaLabel: tr('sim.control.state'), value: JSON.stringify(cap.reported || {}) });
    const msg = el('span', { role: 'status' });
    const send = el('button', { type: 'button', textContent: tr('sim.control.send') });
    send.addEventListener('click', async () => {
      let reported;
      try {
        reported = JSON.parse(state.value || '{}');
        if (reported === null || typeof reported !== 'object' || Array.isArray(reported)) throw new Error();
      } catch {
        msg.className = 'error';
        msg.textContent = tr('sim.control.invalid_json');
        return;
      }
      try {
        await call('trigger_event', { external_capability_id: cap.id, reported, availability: avail.value });
        msg.className = 'ok';
        msg.textContent = tr('sim.control.sent');
      } catch (e) {
        msg.className = 'error';
        msg.textContent = `${tr('sim.control.error')}: ${e && e.message ? e.message : e}`;
      }
    });
    return el('div', { className: 'cap' },
      el('div', {}, el('strong', { textContent: cap.name }), ' ', el('span', { className: 'meta', textContent: `${cap.id} (${cap.type})` })),
      state, el('div', { className: 'row' }, avail, send, msg));
  }
}

if (!customElements.get('sim-control-page')) customElements.define('sim-control-page', SimControlPage);
