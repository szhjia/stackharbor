import { controllable, sessionStale, type Node, type Session } from "../api/types";
import { isAbnormalNodeState } from "./node-state";

const actions = ["start", "stop", "restart"] as const;
const movingStates = new Set(["waiting", "starting", "stopping"]);

export function applicationKey(session: string, target: string) {
  return JSON.stringify([session, target]);
}

export function workspaceName(root: string) {
  return root.split("/").filter(Boolean).at(-1) || root;
}

export function workspaceLabels(sessions: Session[]) {
  const counts = new Map<string, number>();
  for (const {root} of sessions) {
    const name = workspaceName(root);
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  return new Map(sessions.map(({root, identity}) => {
    const name = workspaceName(root);
    return [identity.session_id, counts.get(name) === 1 ? name : root];
  }));
}

export function applicationRows(sessions: Session[], now: number, inventoryUnavailable: boolean, language: string, labels = workspaceLabels(sessions)) {
  return sessions.flatMap(session => {
    const workspace = labels.get(session.identity.session_id) ?? workspaceName(session.root);
    const fresh = !inventoryUnavailable && session.available && !sessionStale(session, now);
    const usable = !inventoryUnavailable && controllable(session, now);
    return (session.snapshot?.nodes ?? []).filter(node => node.kind === "service").map(node => {
      const state = node.state === "running" && node.readiness_checked === true ? "ready" : node.state;
      const observedActive = state === "running" || state === "ready" || state === "started" ||
        (state === "unready" && node.ownership === "session");
      const observedIssue = isAbnormalNodeState(state) ||
        (node.ownership === "session" && node.ports.some(port => port.status === "external"));
      return {
        key: applicationKey(session.identity.session_id, node.id),
        session, workspace, node, state, fresh,
        active: fresh && observedActive,
        issue: !fresh || observedIssue,
        rank: observedIssue ? 0 : observedActive || movingStates.has(state) ? 1 : 2,
        name: node.name || node.id,
        control: !usable ? "Control unavailable" : node.ownership === "external" ? "Observe only" : undefined,
        actions: usable && node.ownership === "session" ? actions.filter(action => node.allowed_actions.includes(action)) : [],
        canReviewPort: usable && node.ownership === "session" && node.allowed_actions.includes("release"),
      };
    });
  }).sort((a, b) => a.rank - b.rank || a.workspace.localeCompare(b.workspace, language) ||
    a.name.localeCompare(b.name, language) || a.key.localeCompare(b.key));
}

export type ApplicationRow = ReturnType<typeof applicationRows>[number];

export function applicationPortLabel(port: Node["ports"][number], ownership: string) {
  if (port.status === "owned") return "Listening";
  if (port.status === "free") return "Configured, free";
  if (port.status === "external") return ownership === "external" ? "External listener" : "Externally occupied";
  return "Unknown";
}
