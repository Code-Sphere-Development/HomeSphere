/** Svelte action: moves the node into <body>, out of every clipping or containing ancestor (tile, popover host). */
export function portal(node: HTMLElement) {
  document.body.appendChild(node);
  return { destroy: () => node.remove() };
}
