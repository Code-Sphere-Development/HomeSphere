/**
 * Svelte action for the scrolling list widgets: when the rows do not all fit
 * the tile, the rows that would be cut off are hidden and a last line
 * "+N weitere" says how many there are, instead of a row cut in half while
 * scrolling. Put it on the scrolling container; rows are its `li` elements
 * (a `section` whose rows are all hidden is hidden too; `rows` is another
 * selector for them, e.g. `.days li`). `text(n)` gives the
 * line's text; with `onmore` the line is a button (for "show all").
 * Idempotent: re-fits on resize and when rows come or go.
 */
export type FitRowsParam = ((n: number) => string) | { text: (n: number) => string; onmore?: () => void; rows?: string };
const parts = (p: FitRowsParam) => (typeof p === 'function' ? { text: p, onmore: undefined, rows: 'li' } : { rows: 'li', ...p });

/**
 * How many rows to hide (counted from the end) so the list fits: the least
 * `h` in 0..total-1 for which `over(h)` is false ("is it still too tall with
 * `h` rows hidden and, for h > 0, the "+N weitere" line shown?"). Hiding more
 * rows never makes the list taller, so a binary search finds it with few
 * layouts and the space left below is less than one row. One row always
 * stays (`total - 1`), even if it does not fit.
 */
export function hiddenCount(total: number, over: (hidden: number) => boolean): number {
  if (total < 2 || !over(0)) return 0;
  let lo = 1;
  let hi = total - 1;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (over(mid)) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

export function fitRows(node: HTMLElement, param: FitRowsParam) {
  let { text: label, onmore, rows: rowSelector } = parts(param);
  let button: HTMLButtonElement | null = null;
  const setText = (s: string) => {
    if (!onmore) {
      button?.remove();
      button = null;
      more.textContent = s;
      return;
    }
    if (!button) {
      button = document.createElement('button');
      button.type = 'button';
      button.className = 'more-rows-button';
      button.setAttribute('aria-haspopup', 'dialog');
      button.addEventListener('click', () => onmore?.());
      more.textContent = '';
      more.appendChild(button);
    }
    button.textContent = s;
  };
  const more = document.createElement('p');
  more.className = 'more-rows';
  more.setAttribute('data-testid', 'more-rows');
  more.style.cssText = 'margin: var(--more-rows-gap, var(--space-2)) 0 0; font-size: var(--font-size-s); color: var(--color-text-muted);';
  let frame = 0;

  const over = () => node.scrollHeight > node.clientHeight + 1;
  const sections = () => Array.from(node.querySelectorAll<HTMLElement>('section'));
  const syncSections = () => {
    for (const s of sections()) s.style.display = Array.from(s.querySelectorAll<HTMLElement>('li')).every((li) => li.style.display === 'none') ? 'none' : '';
  };

  function fit() {
    frame = 0;
    const rows = Array.from(node.querySelectorAll<HTMLElement>(rowSelector));
    for (const r of rows) r.style.display = '';
    syncSections();
    const hadFocus = !!button && document.activeElement === button;
    if (more.parentNode) more.remove();
    if (rows.length < 2 || !over()) return;
    node.appendChild(more);
    const apply = (hidden: number) => {
      rows.forEach((row, i) => (row.style.display = i >= rows.length - hidden ? 'none' : ''));
      syncSections();
      setText(label(hidden));
    };
    // With h = 0 the line is not there: measured above; every h > 0 shows it.
    const hidden = hiddenCount(rows.length, (h) => {
      if (h === 0) return true;
      apply(h);
      return over();
    });
    apply(hidden);
    if (hadFocus) button?.focus();
  }
  const schedule = () => {
    if (!frame) frame = requestAnimationFrame(fit);
  };

  const resize = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(schedule);
  resize?.observe(node);
  // Rows added or removed (not our own style changes), but also our own line: ignore that one.
  const mutations = new MutationObserver((list) => {
    if (list.some((m) => !more.contains(m.target) && Array.from(m.addedNodes).concat(Array.from(m.removedNodes)).some((n) => n !== more))) schedule();
  });
  mutations.observe(node, { childList: true, subtree: true });
  schedule();

  return {
    update(next: FitRowsParam) {
      ({ text: label, onmore, rows: rowSelector } = parts(next));
      schedule();
    },
    destroy() {
      resize?.disconnect();
      mutations.disconnect();
      if (frame) cancelAnimationFrame(frame);
      more.remove();
    }
  };
}
