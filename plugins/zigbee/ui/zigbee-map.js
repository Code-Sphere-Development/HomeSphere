// zigbee-map-page: the mesh as an SVG graph (own force layout, no library)
// with the plugin's hints beside it.
import {
  WEAK_LQI, baseStyle, button, call, dedupeLinks, el, errorText, forceLayout, formatDateTime, hintText, link, loadTexts,
  manageNotice, pageLink, tr
} from './shared.js';

const SVG_NS = 'http://www.w3.org/2000/svg';
const W = 900;
const H = 640;
const POLL_MS = 2000;

function svg(tag, attrs = {}, ...children) {
  const n = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, String(v));
  n.append(...children);
  return n;
}

const mapStyle = `
  .layout { display: flex; flex-wrap: wrap; gap: 1rem; align-items: flex-start; }
  .graph { flex: 3 1 24rem; min-width: 0; overflow: auto; }
  .side { flex: 1 1 14rem; }
  svg { width: 100%; height: auto; max-height: 75vh; border: 1px solid var(--color-border, #8884); border-radius: .5rem; }
  svg text { font-size: 12px; fill: currentColor; }
  svg .edge { stroke: var(--color-text-muted, #888); stroke-width: 1.5; }
  svg .edge.weak { stroke: var(--color-problem, #c00); stroke-width: 2.5; stroke-dasharray: 7 5; }
  svg .label { paint-order: stroke; stroke: Canvas; stroke-width: 3px; font-size: 11px; }
  svg .node { fill: Canvas; stroke: currentColor; stroke-width: 2; }
  svg a:focus-visible .node, svg a:hover .node { stroke-width: 4; }
  ul.hints { padding-left: 1.1rem; }
  .legend { font-size: .85rem; }
`;

class ZigbeeMapPage extends HTMLElement {
  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.load();
  }

  disconnectedCallback() {
    this.gone = true;
    clearTimeout(this.pollTimer);
  }

  render(...nodes) {
    this.shadowRoot.replaceChildren(el('style', { textContent: baseStyle + mapStyle }), ...nodes);
  }

  async load() {
    try {
      // Refreshing sends a network map request into the mesh: level manage only.
      const [map, coordinator] = await Promise.all([call('network_map'), call('coordinator')]);
      this.map = map;
      this.canManage = coordinator.level === 'manage';
      this.render(this.view());
      if (this.map.state === 'running') this.poll();
    } catch (e) {
      this.render(el('p', { className: 'error', role: 'alert', textContent: `${tr('zigbee.error')}: ${errorText(e)}` }));
    }
  }

  poll() {
    clearTimeout(this.pollTimer);
    this.pollTimer = setTimeout(async () => {
      if (this.gone) return;
      try {
        this.map = await call('network_map');
        this.render(this.view());
        if (this.map.state === 'running') this.poll();
      } catch (e) {
        // Stop polling and say why (a reload starts again).
        this.render(this.view(), el('p', { className: 'error', role: 'alert', textContent: `${tr('zigbee.error')}: ${errorText(e)}` }));
      }
    }, POLL_MS);
  }

  view() {
    const m = this.map;
    const status = el('p', { role: 'status' });
    const refresh = button(tr('zigbee.map.refresh'), async () => {
      refresh.disabled = true;
      try {
        await call('network_map_refresh');
        this.map = { ...this.map, state: 'running' };
        this.render(this.view());
        this.poll();
      } catch (e) {
        status.className = 'error';
        status.textContent = errorText(e);
        refresh.disabled = false;
      }
    });
    if (m.state === 'running') refresh.disabled = true;
    const head = el('div', { className: 'row' }, link(`← ${tr('zigbee.overview.title')}`, pageLink('overview')), this.canManage ? refresh : '');
    const info = [];
    if (m.state === 'running') info.push(el('p', { role: 'status', textContent: `⟳ ${tr('zigbee.map.running')}` }));
    if (m.state === 'failed') info.push(el('p', { className: 'error', role: 'alert', textContent: `✖ ${tr('zigbee.map.failed')}: ${m.error || tr('zigbee.value.unknown')}` }));
    if (m.at && m.state !== 'running') info.push(el('p', { className: 'meta', textContent: `${tr('zigbee.map.at')}: ${formatDateTime(Date.parse(m.at)) || m.at}` }));
    const body = (m.nodes || []).length === 0
      ? el('p', { className: 'meta', textContent: tr('zigbee.map.empty') })
      : el('div', { className: 'layout' }, el('div', { className: 'graph' }, this.graph(), this.legend()), this.hints());
    return el('div', {}, el('h2', { textContent: tr('zigbee.map.title') }), head, this.canManage ? '' : manageNotice(), status, ...info, body);
  }

  graph() {
    const nodes = this.map.nodes;
    const links = dedupeLinks(this.map.links || [], nodes);
    const pos = forceLayout(nodes, links, W, H);
    const root = svg('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': tr('zigbee.map.title') });
    for (const l of links) {
      const a = pos.get(l.source);
      const b = pos.get(l.target);
      const weak = l.linkquality !== null && l.linkquality < WEAK_LQI;
      root.append(svg('line', { class: weak ? 'edge weak' : 'edge', x1: a.x, y1: a.y, x2: b.x, y2: b.y }));
    }
    for (const l of links) { // labels above all lines
      const a = pos.get(l.source);
      const b = pos.get(l.target);
      const weak = l.linkquality !== null && l.linkquality < WEAK_LQI;
      const lq = l.linkquality === null ? '?' : Math.round(l.linkquality);
      root.append(svg('text', { class: 'label', x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, 'text-anchor': 'middle' }, `${weak ? '⚠ ' : ''}LQI ${lq}`));
    }
    for (const n of nodes) {
      const p = pos.get(n.ieee);
      const shape = n.type === 'Coordinator'
        ? svg('rect', { class: 'node', x: p.x - 13, y: p.y - 13, width: 26, height: 26 })
        : n.type === 'Router'
          ? svg('circle', { class: 'node', cx: p.x, cy: p.y, r: 11 })
          : svg('polygon', { class: 'node', points: `${p.x},${p.y - 11} ${p.x + 11},${p.y} ${p.x},${p.y + 11} ${p.x - 11},${p.y}` });
      const title = svg('title', {}, `${n.name} (${tr(`zigbee.type.${n.type}`)})`);
      const label = svg('text', { x: p.x, y: p.y + 26, 'text-anchor': 'middle', class: 'label' }, n.name);
      const a = svg('a', { href: n.type === 'Coordinator' ? pageLink('overview') : pageLink('device', { ieee: n.ieee }) }, title, shape, label);
      root.append(a);
    }
    return root;
  }

  legend() {
    return el('p', { className: 'legend', textContent: tr('zigbee.map.legend', { weak: WEAK_LQI }) });
  }

  hints() {
    const hints = this.map.hints || [];
    const side = el('div', { className: 'side' }, el('h3', { textContent: tr('zigbee.map.hints') }));
    if (hints.length === 0) side.append(el('p', { className: 'ok', textContent: `✔ ${tr('zigbee.map.no_hints')}` }));
    else side.append(el('ul', { className: 'hints' }, ...hints.map((h) => el('li', { textContent: `⚠ ${hintText(h)}` }))));
    return side;
  }
}

if (!customElements.get('zigbee-map-page')) customElements.define('zigbee-map-page', ZigbeeMapPage);
