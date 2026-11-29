import {fireEvent, render, screen, within} from "@testing-library/react";
import {MemoryRouter} from "react-router";
import {expect, it} from "vitest";
import type {Node, Session, Resource} from "../api/types";
import {Workspaces} from "../pages/Workspaces";
import {Resources} from "../pages/Resources";
import {PreferencesProvider} from "../lib/preferences";

const metric = {known: false, partial: false, sampled_at: null, rss_bytes: null, cpu_percent: null, uptime_millis: null};
const identity = {session_id: "session-a", workspace_id: "workspace", protocol_version: 1, capabilities: []};
const node: Node = {id: "api", name: "API", project_id: "app", kind: "service", state: "running", reason: "", ownership: "session", allowed_actions: [], resource_refs: [], depends_on: [], metric, ports: []};
const session: Session = {identity, root: "/projects/long-parent/api", terminal: "Terminal", tty: "/dev/ttys001", pid: 123, available: true, stale: false, last_seen: null, started_at: new Date().toISOString(), snapshot: {
  identity, revision: 1, observed_at: new Date().toISOString(), nodes: [node, {...node, id: "web", state: "blocked"}, {...node, id: "build", kind: "task", state: "failed"}, {...node, id: "test", kind: "task", state: "running"}], processes: [], containers: [], diagnostics: [],
}};
it("shows session identity and health while keeping runtime node counts out of workspace management", () => {
  render(<MemoryRouter><Workspaces sessions={[session]} now={Date.now()} /></MemoryRouter>);
  expect(screen.getAllByRole("columnheader").map(header => header.textContent)).toEqual(["Workspace", "Status", "Session"]);
  const cells = within(screen.getAllByRole("row")[1]).getAllByRole("cell");
  expect(cells.map(cell => cell.textContent)).toEqual(["api", "Live", "session-a"]);
  expect(within(cells[0]).getByRole("link", {name: session.root})).toHaveAttribute("href", "/workspaces/session-a");
  expect(screen.queryByText(session.root)).not.toBeInTheDocument();
  expect(screen.queryByText(session.tty!)).not.toBeInTheDocument();
  for (const query of ["/projects/long-parent", "/dev/ttys001", "123"]) {
    fireEvent.change(screen.getByRole("textbox"), {target: {value: query}});
    expect(screen.getByRole("link", {name: session.root})).toBeVisible();
  }
});
it("distinguishes a missing snapshot from a connected workspace with no nodes", () => {
  render(<MemoryRouter><Workspaces sessions={[{...session, snapshot: undefined}, {...session, identity: {...identity, session_id: "empty"}, snapshot: {...session.snapshot!, nodes: []}}]} now={Date.now()} /></MemoryRouter>);
  const rows = screen.getAllByRole("row").slice(1);
  expect(within(rows[0]).getByText("stale")).toBeVisible();
  expect(within(rows[1]).getByText("Live")).toBeVisible();
  expect(screen.queryByRole("button", {name: /close selected/i})).not.toBeInTheDocument();
});
it("shows compact workspace names in resources without duplicating shared physical rows", () => {
  const second = {...session, root: "/other/api", identity: {...identity, session_id: "session-b"}};
  const resource: Resource = {id: "process:123", pid: 123, kind: "process", identity_known: true, metric, references: [session, second].map(s => ({session_id: s.identity.session_id, workspace_id: "workspace", node_ids: ["api"], nodes: [{id: "api", state: "running", ownership: "session", role: "owner"}]}))};
  render(<MemoryRouter><Resources resources={[resource]} sessions={[session, second]} /></MemoryRouter>);
  expect(screen.getAllByRole("row")).toHaveLength(2);
  const cells = within(screen.getAllByRole("row")[1]).getAllByRole("cell");
  expect(cells[0]).toHaveTextContent("api+1");
  expect(cells[0]).toHaveTextContent("1 more associated nodes");
  const links = within(cells[1]).getAllByRole("link");
  expect(links.map(link => link.textContent)).toEqual(["api", "api"]);
  expect(links.map(link => link.getAttribute("href"))).toEqual(["/workspaces/session-a", "/workspaces/session-b"]);
  expect(links.map(link => link.getAttribute("title"))).toEqual([session.root, second.root]);
  expect(within(cells[2]).getAllByRole("button")).toHaveLength(2);
  fireEvent.click(within(cells[2]).getByRole("button", {name: `Show 1 nodes for ${session.root}`}));
  expect(within(cells[2]).getByRole("link", {name: session.root})).toHaveAttribute("href", "/workspaces/session-a");
  expect(within(cells[2]).getByRole("link", {name: "Logs for api"})).toHaveAttribute("href", "/workspaces/session-a/logs?target=api");
  expect(screen.getAllByRole("row")).toHaveLength(2);
});
it("names the data table and identifies every column header", () => {
  render(<MemoryRouter><Workspaces sessions={[session]} now={Date.now()} /></MemoryRouter>);
  expect(screen.getByRole("table", {name: "workspaces"})).toBeVisible();
  for (const header of screen.getAllByRole("columnheader")) {
    expect(header).toHaveAttribute("scope", "col");
  }
});
it("localizes the data table accessible name", () => {
  localStorage.setItem("stackharbor.language", "zh-CN");
  try {
    render(<PreferencesProvider><MemoryRouter><Workspaces sessions={[session]} now={Date.now()} /></MemoryRouter></PreferencesProvider>);
    expect(screen.getByRole("table", {name: "工作区"})).toBeVisible();
  } finally {
    localStorage.clear();
  }
});
