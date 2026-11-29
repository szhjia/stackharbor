import { expect, it } from "vitest";
import type { Node, Session } from "../api/types";
import { applicationPortLabel, applicationRows } from "../lib/applications";

const now = Date.UTC(2026, 10, 29);
const metric = {known: false, partial: false, sampled_at: null, rss_bytes: null, cpu_percent: null, uptime_millis: null};
const node: Node = {
  id: "app/api", name: "API", kind: "service", project_id: "app", state: "running", reason: "",
  ownership: "session", allowed_actions: ["start", "stop", "restart"], resource_refs: ["process:1", "process:2"],
  depends_on: [], metric, ports: [],
};
const port = {port: 5102, status: "owned", reason: "", resource_refs: []};
function session(id: string, root: string, nodes: Node[]): Session {
  const identity = {session_id: id, workspace_id: root, protocol_version: 1, capabilities: ["logs"]};
  return {identity, root, pid: 1, started_at: "", last_seen: null, available: true, stale: false,
    snapshot: {identity, revision: 1, observed_at: new Date(now).toISOString(), nodes, processes: [], containers: [], diagnostics: []}};
}

it("uses exact session and node identities and leaves processes, tasks and dependencies out of the application list", () => {
  const left = session("first", "/work/first/app", [node, {...node, id: "task", kind: "task"}, {...node, id: "database", kind: "resource"}]);
  const right = session("second", "/work/second/app", [node]);
  const rows = applicationRows([left, right], now, false, "en");
  expect(rows.map(row => row.workspace)).toEqual([left.root, right.root]);
  expect(new Set(rows.map(row => row.key)).size).toBe(2);
  expect(rows.map(row => row.node.id)).toEqual([node.id, node.id]);
});

it("distinguishes readiness, liveness and stale observations", () => {
  const current = session("one", "/work/one", [node, {...node, id: "verified", readiness_checked: true}, {...node, id: "unprobed", state: "started"}]);
  const fresh = applicationRows([current], now, false, "en");
  expect(fresh.map(row => [row.node.id, row.state, row.active])).toEqual([
    ["app/api", "running", true], ["unprobed", "started", true], ["verified", "ready", true],
  ]);
  for (const rows of [applicationRows([current], now + 5001, false, "en"), applicationRows([current], now, true, "en")]) {
    expect(rows.every(row => !row.fresh && !row.active && row.issue && !row.actions.length)).toBe(true);
    expect(rows.every(row => row.control === "Control unavailable")).toBe(true);
  }
});

it("keeps application order through a stale observation", () => {
  const current = session("one", "/work/one", [
    {...node, id: "a", name: "A stopped", state: "stopped"},
    {...node, id: "z", name: "Z running"},
  ]);
  const fresh = applicationRows([current], now, false, "en");
  const stale = applicationRows([current], now + 5001, false, "en");
  expect(fresh.map(row => row.node.id)).toEqual(["z", "a"]);
  expect(stale.map(row => row.node.id)).toEqual(["z", "a"]);
  expect(stale.every(row => !row.actions.length)).toBe(true);
});

it("sorts conflicts ahead of healthy applications and keeps observe-only external listeners distinct", () => {
  const external = {...port, status: "external"};
  const current = session("one", "/work/one", [
    {...node, name: "Stopped", id: "stopped", state: "stopped", ports: [{...port, status: "free"}]},
    {...node, name: "Observe", id: "observe", ownership: "external", ports: [external]},
    {...node, name: "Conflict", id: "conflict", state: "stopped", ports: [external], allowed_actions: ["start", "release"]},
  ]);
  const rows = applicationRows([current], now, false, "en");
  expect(rows.map(row => [row.name, row.issue, row.actions, row.canReviewPort])).toEqual([
    ["Conflict", true, ["start"], true],
    ["Observe", false, [], false],
    ["Stopped", false, ["start", "stop", "restart"], false],
  ]);
  expect(rows.map(row => applicationPortLabel(row.node.ports[0], row.node.ownership))).toEqual([
    "Externally occupied", "External listener", "Configured, free",
  ]);
  expect(applicationPortLabel(port, "session")).toBe("Listening");
  expect(applicationPortLabel({...port, status: "unknown"}, "session")).toBe("Unknown");
});
