export interface TrackedOperation { session_id: string; id: string; applicationTargets?: string[] }
const key = "stackharbor.tracked-operations";
const limit = 100;

// Keep lookup identities and their application targets for this tab.
export function readTrackedOperations(): TrackedOperation[] {
  try {
    const saved: unknown = JSON.parse(sessionStorage.getItem(key) ?? "[]");
    if (!Array.isArray(saved)) return [];
    const valid = saved.slice(-limit).filter((item): item is TrackedOperation =>
      item != null && typeof item === "object" && typeof item.session_id === "string" && Boolean(item.session_id)
      && typeof item.id === "string" && Boolean(item.id));
    return [...new Map(valid.map(({session_id, id, applicationTargets}) => {
      const targets = Array.isArray(applicationTargets)
        ? applicationTargets.filter(target => typeof target === "string" && target.length > 0)
        : [];
      return [JSON.stringify([session_id, id]), {session_id, id, ...(targets.length ? {applicationTargets: targets} : {})}];
    })).values()];
  } catch { return []; }
}

export function rememberTrackedOperations(operations: TrackedOperation[]) {
  try { sessionStorage.setItem(key, JSON.stringify(operations.slice(-limit))); }
  catch { /* Current-tab tracking still works when storage is unavailable. */ }
}
