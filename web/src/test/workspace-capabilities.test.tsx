import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { App } from "../App";
import { api } from "../api/client";
import { desktop, type SetupStatus } from "../desktop/bridge";
import type { Inventory } from "../api/types";

const total = { count: 0, known_memory_count: 0, known_cpu_count: 0, memory_bytes: null, cpu_percent: null, partial: false, sampled_at: null };
const inventory: Inventory = { sessions: [], resources: [], totals: { processes: total, containers: total }, partial: false, collected_at: new Date().toISOString(), event_cursor: "event:1" };
const installed: SetupStatus = {
  complete: true, version: "1", bundle_id: "com.xahacktech.stackharbor", installed_path: "/Applications/StackHarbor.app",
  cli_path: "/home/user/.local/bin/stackharbor", skill_path: "/home/user/.agents/skills/stackharbor", path_blocks_written: false,
  path_targets: { bash: "/home/user/.bash_profile", zsh: "/home/user/.zprofile" }, path_target_error: null,
  agreement: { version: "1", hash: "agreement", accepted: true }, autostart: { enabled: false, status: "off" }, background: { status: "enabled" }, conflicts: [], issues: [],
};
beforeEach(() => {
  localStorage.clear();
  history.replaceState(null, "", "/workspaces");
  vi.stubGlobal("EventSource", class { addEventListener() {} close() {} });
  vi.spyOn(api, "bootstrap").mockResolvedValue({ csrf: "browser", expires_at: "later" });
  vi.spyOn(api, "inventory").mockResolvedValue(inventory);
  vi.spyOn(api, "workspaces").mockResolvedValue({ workspaces: [{ root: "/configured/offline", namespace: "personal", workspace: "stackharbor.workspace.yaml", state: "offline" }] });
});
afterEach(() => { delete window.__STACKHARBOR_DESKTOP__; vi.unstubAllGlobals(); });
function mount() {
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><App /></QueryClientProvider>);
}

it.each([undefined, []] as (string[] | undefined)[])("preserves a legacy browser workspace page without catalogue requests or unsupported actions (capabilities: %s)", async capabilities => {
  vi.mocked(api.inventory).mockResolvedValue({ ...inventory, capabilities });
  vi.mocked(api.workspaces).mockRejectedValue(new Error("Legacy catalogue route is unsupported"));
  mount();
  expect(await screen.findByText("Start a foreground workspace with stackharbor to see its live session.")).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Open sessions" })).not.toBeInTheDocument();
  expect(screen.queryByRole("table", { name: "workspaces" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Add workspace…" })).not.toBeInTheDocument();
  expect(screen.queryByRole("heading", { name: "Configured workspaces" })).not.toBeInTheDocument();
  expect(screen.queryByText("Workspace catalogue unavailable")).not.toBeInTheDocument();
  expect(screen.queryByText("Legacy catalogue route is unsupported")).not.toBeInTheDocument();
  expect(api.workspaces).not.toHaveBeenCalled();
});

it("enables catalogue add/open only when a managed browser gateway advertises support", async () => {
  vi.mocked(api.inventory).mockResolvedValue({ ...inventory, capabilities: ["workspace_catalogue"] });
  mount();
  expect(await screen.findByText("/configured/offline")).toBeVisible();
  expect(screen.getByRole("heading", { name: "Configured workspaces" })).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Open sessions" })).not.toBeInTheDocument();
  expect(screen.queryByText("No open workspace sessions")).not.toBeInTheDocument();
  expect(screen.queryByRole("table", { name: "workspaces" })).not.toBeInTheDocument();
  expect(screen.getByRole("searchbox", { name: "Search configured workspaces" })).toHaveAttribute("id", "workspace-catalogue-search");
  expect(screen.getByRole("button", { name: "Add workspace…" })).toHaveAttribute("aria-expanded", "false");
  expect(screen.getByRole("button", { name: "Open workspace" })).toBeEnabled();
  await userEvent.click(screen.getByRole("button", { name: "Add workspace…" }));
  expect(screen.queryByRole("button", { name: "Choose folder…" })).not.toBeInTheDocument();
  expect(api.workspaces).toHaveBeenCalledTimes(1);
});

it("retains the native catalogue and folder picker independently of browser capabilities", async () => {
  window.__STACKHARBOR_DESKTOP__ = { namespace: "personal" };
  vi.spyOn(desktop, "status").mockResolvedValue(installed);
  mount();
  expect(await screen.findByText("/configured/offline")).toBeVisible();
  await userEvent.click(screen.getByRole("button", { name: "Add workspace…" }));
  expect(screen.getByRole("button", { name: "Add workspace" })).toBeVisible();
  expect(screen.getByRole("button", { name: "Choose folder…" })).toBeVisible();
  expect(api.workspaces).toHaveBeenCalledTimes(1);
});

it("links from applications to workspaces with blocked recovery", async () => {
  history.replaceState(null, "", "/");
  vi.mocked(api.inventory).mockResolvedValue({ ...inventory, capabilities: ["workspace_catalogue"] });
  vi.mocked(api.workspaces).mockResolvedValue({ workspaces: [{ root: "/configured/blocked", namespace: "personal", state: "recovery_required", recovery: { state: "blocked", findings: [{ code: "scope_unavailable" }] } }] });
  mount();
  expect(await screen.findByRole("link", { name: "View workspace recovery" })).toHaveAttribute("href", "/workspaces");
  expect(screen.getByText("Workspaces awaiting recovery: 1")).toBeVisible();
});

it("lists an exact managed session in the catalogue once and keeps terminal-only sessions reachable", async () => {
  const identity = { session_id: "managed", workspace_id: "managed-root", protocol_version: 1, capabilities: [] };
  const session = {
    identity, root: "/configured/managed", pid: 1, available: true, stale: false, started_at: "", last_seen: null,
    snapshot: {identity, revision: 1, observed_at: new Date().toISOString(), nodes: [], processes: [], containers: [], diagnostics: []},
  };
  const terminal = {...session, root: "/terminal/live", identity: {...identity, session_id: "terminal"}};
  vi.mocked(api.inventory).mockResolvedValue({...inventory, capabilities: ["workspace_catalogue"], sessions: [session, terminal]});
  vi.mocked(api.workspaces).mockResolvedValue({workspaces: [{
    root: session.root, namespace: "personal", state: "running",
    session: {...identity, root: session.root, pid: 1},
  }]});
  mount();
  expect(await screen.findByRole("link", {name: "View session"})).toHaveAttribute("href", "/workspaces/managed");
  expect(await screen.findByRole("link", {name: terminal.root})).toHaveAttribute("href", "/workspaces/terminal");
  expect(screen.queryByRole("link", {name: session.root})).not.toBeInTheDocument();
  expect(screen.getAllByRole("row")).toHaveLength(2);
});
