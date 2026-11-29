// Health and identity failures need attention even when a process still owns its ports.
export function isAbnormalNodeState(state: string) {
  return ["failed", "error", "blocked", "unready", "unavailable", "unhealthy", "unknown"].includes(state);
}
