/**
 * Svelte action: calls `cb(true)` once the node is (nearly) in the viewport
 * and `cb(false)` when it leaves again, so a widget can load its extra data
 * lazily. Without IntersectionObserver the node counts as visible.
 */
export function inView(node: HTMLElement, cb: (visible: boolean) => void) {
  if (typeof IntersectionObserver === 'undefined') {
    cb(true);
    return {};
  }
  const io = new IntersectionObserver((entries) => {
    for (const e of entries) cb(e.isIntersecting);
  }, { rootMargin: '120px' });
  io.observe(node);
  return { destroy: () => io.disconnect() };
}
