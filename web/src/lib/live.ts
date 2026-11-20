import { subscribe, unsubscribe } from './ws';

type SubFns = { subscribe: (ids: string[]) => void; unsubscribe: (ids: string[]) => void };

/**
 * Keeps the WebSocket subscribed to exactly the capabilities a view shows
 * (Spec 7.14 "Echtzeit gezielt"). set() subscribes what is new and
 * unsubscribes what is gone (no churn for capabilities that stay); stop()
 * unsubscribes everything when the view goes away.
 */
export function createCapabilityWatcher(ws: SubFns = { subscribe, unsubscribe }) {
  let current = new Set<string>();
  return {
    set(ids: string[]) {
      const next = new Set(ids.filter(Boolean));
      const added = [...next].filter((id) => !current.has(id));
      const removed = [...current].filter((id) => !next.has(id));
      current = next;
      if (added.length > 0) ws.subscribe(added);
      if (removed.length > 0) ws.unsubscribe(removed);
    },
    stop() {
      if (current.size > 0) ws.unsubscribe([...current]);
      current = new Set();
    }
  };
}
