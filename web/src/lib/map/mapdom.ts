import { mdiCellphone } from '@mdi/js';
import type { MapEntry } from './mapdata';

/**
 * DOM of the markers, built with createElement/textContent (names are the
 * users' text, never HTML) and coloured through the theme's CSS variables.
 */

const SVG_NS = 'http://www.w3.org/2000/svg';

/** A person (initials) or device (phone symbol) marker; `selected` and `stale` are classes, see Map.svelte. */
export function markerElement(e: Pick<MapEntry, 'kind' | 'initials' | 'color' | 'stale'>, selected: boolean): HTMLElement {
  const el = document.createElement('div');
  el.className = `hs-marker ${e.kind}`;
  el.style.setProperty('--marker', e.color);
  el.classList.toggle('stale', e.stale);
  el.classList.toggle('selected', selected);
  if (e.kind === 'person') {
    const span = document.createElement('span');
    span.textContent = e.initials;
    el.append(span);
  } else {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute('d', mdiCellphone);
    p.setAttribute('fill', 'currentColor');
    svg.append(p);
    el.append(svg);
  }
  return el;
}

/** The permanent name on a zone circle. */
export function zoneLabelElement(name: string, color: string): HTMLElement {
  const el = document.createElement('span');
  el.className = 'hs-zone-name';
  el.style.setProperty('--zone', color);
  el.textContent = name;
  return el;
}
