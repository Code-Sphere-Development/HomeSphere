/**
 * Scrolls the page while a drag holds the pointer near the top or bottom
 * edge of the viewport (within EDGE px), so targets off screen can be
 * reached (phones). `update` with the pointer's clientY on every move,
 * `stop` when the drag ends. The speed grows towards the edge.
 */
export const EDGE = 48;
const MAX_STEP = 18;

export function createAutoScroll(win: Window = window) {
  let y: number | null = null;
  let frame = 0;
  const step = () => {
    frame = 0;
    if (y === null) return;
    const h = win.innerHeight;
    const d = y < EDGE ? -(EDGE - y) : y > h - EDGE ? EDGE - (h - y) : 0;
    if (d === 0) return;
    win.scrollBy(0, Math.sign(d) * Math.max(2, Math.round((Math.min(Math.abs(d), EDGE) / EDGE) * MAX_STEP)));
    frame = win.requestAnimationFrame(step);
  };
  return {
    update(clientY: number) {
      y = clientY;
      if (!frame) frame = win.requestAnimationFrame(step);
    },
    stop() {
      y = null;
      if (frame) win.cancelAnimationFrame(frame);
      frame = 0;
    }
  };
}
