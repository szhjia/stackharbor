import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { expect, it, vi } from "vitest";
import { WorkspaceDetail } from "../pages/WorkspaceDetail";
import type { Node, Session } from "../api/types";

const identity = {session_id: "exact", workspace_id: "workspace", protocol_version: 1, capabilities: []};
const node: Node = {id: "backend/api", name: "API", project_id: "backend", kind: "resource", state: "running", reason: "",
  ownership: "session", allowed_actions: ["restart", "stop"], resource_refs: ["process:123:456"], depends_on: ["db"],
  metric: {known: true, partial: false, sampled_at: null, rss_bytes: 1048576, cpu_percent: 2, uptime_millis: null},
  ports: [{port: 5102, status: "owned", reason: "", resource_refs: []}]};
function fixture(): Session {
  return {identity, root: "/fixture", pid: 123, available: true, stale: false, started_at: new Date().toISOString(), last_seen: null,
    snapshot: {identity, revision: 1, observed_at: new Date().toISOString(), nodes: [node], processes: [], containers: [], diagnostics: []}};
}
it("compact node rows expose only allowed actions, retain menus across refresh and request review rather than execute", async () => {
  const session = fixture();
  const onPlan = vi.fn();
  const cache = new QueryClient();
  const props = {session, now: Date.now(), connected: true, onPlan, tab: "dependencies", target: "", onTabChange: vi.fn(), onTargetChange: vi.fn()};
  const view = (current = session) => <QueryClientProvider client={cache}><MemoryRouter><WorkspaceDetail {...props} session={current} /></MemoryRouter></QueryClientProvider>;
  const mounted = render(view());
  expect(screen.getAllByRole("columnheader").map(e => e.textContent)).toEqual(["Select", "Resource", "State", "Ports", "CPU", "Memory", "Actions"]);
  expect(screen.getByRole("link", {name: "Logs for backend/api"})).toHaveAttribute("href", "/workspaces/exact/logs?target=backend%2Fapi");
  await userEvent.click(screen.getByRole("button", {name: "Actions for backend/api"}));
  expect(screen.queryByRole("menuitem", {name: "Start"})).not.toBeInTheDocument();
  mounted.rerender(view(structuredClone(session)));
  await userEvent.click(screen.getByRole("menuitem", {name: "Restart"}));
  expect(onPlan).toHaveBeenCalledWith([{session, action: "restart", targets: ["backend/api"]}]);
  await userEvent.click(screen.getByRole("button", {name: "Actions for backend/api"}));
  mounted.rerender(view({...session, stale: true}));
  expect(screen.getByRole("menuitem", {name: "Stop"})).toHaveAttribute("aria-disabled", "true");
  await userEvent.click(screen.getByRole("menuitem", {name: "Stop"}));
  expect(onPlan).toHaveBeenCalledTimes(1);
});
it("node hover cards retain ownership, dependency, resource and port diagnostics", async () => {
  const session = fixture();
  render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><WorkspaceDetail session={session} now={Date.now()} connected onPlan={() => {}} tab="dependencies" target="" onTabChange={() => {}} onTargetChange={() => {}} /></MemoryRouter></QueryClientProvider>);
  await userEvent.hover(screen.getByRole("button", {name: "Node details: backend/api"}));
  expect(await screen.findByText("process:123:456")).toBeVisible();
  expect(screen.getByText("db")).toBeVisible();
  await userEvent.unhover(screen.getByRole("button", {name: "Node details: backend/api"}));
  await userEvent.hover(screen.getByRole("button", {name: "Port details: backend/api"}));
  expect(await screen.findByText("Port 5102")).toBeVisible();
  expect(screen.getByText("owned")).toBeVisible();
});
it("opens the application list and batch controls with the exact session scope", () => {
  const session = fixture();
  session.snapshot!.nodes.push({...node, kind: "service", id: "app/api"});
  render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><WorkspaceDetail
    session={session} now={Date.now()} connected onPlan={() => {}} tab="session" target="" onTabChange={() => {}} onTargetChange={() => {}}
  /></MemoryRouter></QueryClientProvider>);
  expect(screen.getByRole("link", {name: "View applications"})).toHaveAttribute("href", "/?scope=exact");
  expect(screen.getByRole("link", {name: "Batch operations"})).toHaveAttribute("href", "/?scope=exact&bulk=1");
  expect(screen.getByRole("link", {name: "Runtime diagnostics"})).toHaveAttribute("href", "/resources?session=exact");
  expect(screen.queryByRole("table")).not.toBeInTheDocument();
});
