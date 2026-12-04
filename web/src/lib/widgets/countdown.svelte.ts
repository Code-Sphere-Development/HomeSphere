/**
 * A clock for countdowns: `now` (epoch ms) follows the wall clock every
 * second while `until()` gives a point in the future, and stops at that
 * point (or as soon as `until()` is undefined). Call it in a component's
 * script so the timer ends with the component.
 */
export function createCountdownClock(until: () => number | undefined): { readonly now: number } {
  let now = $state(Date.now());
  $effect(() => {
    const end = until();
    if (end === undefined) return;
    now = Date.now();
    if (now >= end) return;
    const h = setInterval(() => {
      now = Date.now();
      if (now >= end) clearInterval(h);
    }, 1000);
    return () => clearInterval(h);
  });
  return {
    get now() {
      return now;
    }
  };
}
