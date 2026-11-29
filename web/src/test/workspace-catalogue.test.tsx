import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useLocation } from "react-router";
import { WorkspaceCatalogue } from "../desktop/WorkspaceCatalogue";
import { api, ApiFailure } from "../api/client";
import { desktop } from "../desktop/bridge";
import type { WorkspaceEntry } from "../api/types";
const offline: WorkspaceEntry = { root: "/projects/api", namespace: "personal", workspace: "stackharbor.workspace.yaml", state: "offline" };
beforeEach(() => { vi.spyOn(api, "workspaces").mockResolvedValue({ workspaces: [offline] }); });
afterEach(() => { delete window.__STACKHARBOR_DESKTOP__; });
function Location() { const route = useLocation(); return <p data-testid="route">{route.pathname}</p>; }
function mount() { return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter><WorkspaceCatalogue /><Location /></MemoryRouter></QueryClientProvider>); }

it("lists configured offline workspaces and refuses blind open for uncertain recovery", async () => {
  vi.mocked(api.workspaces).mockResolvedValue({ workspaces: [offline, { ...offline, root: "/projects/uncertain", state: "recovery_required", issues: ["Unclean engine exit"] }] });
  mount();
  expect(await screen.findByText(offline.root)).toBeVisible();
  const uncertain = screen.getByText("/projects/uncertain").closest("li")!;
  expect(within(uncertain).getByText("recovery_required")).toBeVisible();
  expect(within(uncertain).getByText("Unclean engine exit")).toBeVisible();
  expect(within(uncertain).getByRole("button", { name: "Open workspace" })).toBeDisabled();
  expect(screen.queryByRole("button", { name: "Choose folder…" })).not.toBeInTheDocument();
});

it("shows common catalogue information once and keeps custom configuration on its card", async () => {
  const detected = { ...offline, root: "/projects/detected", workspace: undefined };
  vi.mocked(api.workspaces).mockResolvedValue({ workspaces: [detected, offline] });
  mount();

  const detectedCard = (await screen.findByText(detected.root)).closest("article")!;
  const customCard = screen.getByText(offline.root).closest("article")!;
  expect(within(detectedCard).getByRole("heading", { name: "detected" })).toBeVisible();
  expect(within(detectedCard).queryByText("Auto-detected")).not.toBeInTheDocument();
  expect(within(customCard).getByText(offline.workspace!)).toBeVisible();
  expect(screen.getAllByText(offline.namespace)).toHaveLength(1);
  const summary = screen.getByLabelText("Catalogue information");
  expect(summary.nextElementSibling).toBe(screen.getByRole("region", { name: "Configured workspaces" }));
  expect(within(summary).getByText(offline.namespace)).toBeVisible();
  expect(within(summary).getByText("Auto-detected")).toBeVisible();
  expect(summary.closest("details")).toBeNull();
});

it("keeps distinct namespaces on their respective workspace cards", async () => {
  const shared = { ...offline, root: "/team/api", namespace: "team" };
  vi.mocked(api.workspaces).mockResolvedValue({ workspaces: [offline, shared] });
  mount();

  const personalCard = (await screen.findByText(offline.root)).closest("article")!;
  const teamCard = screen.getByText(shared.root).closest("article")!;
  expect(within(personalCard).getByText(offline.namespace)).toBeVisible();
  expect(within(teamCard).getByText(shared.namespace)).toBeVisible();
  expect(screen.queryByLabelText("Catalogue information")).not.toBeInTheDocument();
});

it("bounds the catalogue, keeps recovery visible first, and searches across every page", async () => {
  const entries = Array.from({ length: 11 }, (_, index) => ({ ...offline, root: `/projects/item-${index + 1}` }));
  vi.mocked(api.workspaces).mockResolvedValue({ workspaces: [...entries, { ...offline, root: "/projects/recovery", state: "recovery_required" }] });
  mount();

  expect(await screen.findByText("1–8 of 12 workspaces")).toBeVisible();
  expect(screen.getAllByRole("article")).toHaveLength(8);
  expect(screen.getAllByRole("article")[0]).toHaveTextContent("/projects/recovery");
  await userEvent.click(screen.getByRole("button", { name: "Next page" }));
  expect(await screen.findByText("9–12 of 12 workspaces")).toBeVisible();
  expect(screen.getAllByRole("article")).toHaveLength(4);

  const search = screen.getByRole("searchbox", { name: "Search configured workspaces" });
  await userEvent.type(search, "/projects/item-2");
  expect(await screen.findByText("1 workspace")).toBeVisible();
  expect(screen.getAllByRole("article")).toHaveLength(1);
  expect(screen.getByText("/projects/item-2")).toBeVisible();
  await userEvent.clear(search);
  await userEvent.type(search, "no such workspace");
  expect(await screen.findByText("No configured workspaces match this search.")).toBeVisible();
  await userEvent.click(screen.getByRole("button", { name: "Clear search" }));
  expect(await screen.findByText("1–8 of 12 workspaces")).toBeVisible();
});

it("shows recovery evidence and enables open only after a successful recheck", async () => {
  const blocked: WorkspaceEntry = { ...offline, state: "recovery_required", recovery: { state: "blocked", findings: [{ code: "workspace_process_present", pid: 42 }, { code: "port_in_use", port: 43123 }] } };
  vi.mocked(api.workspaces).mockResolvedValueOnce({ workspaces: [blocked] }).mockResolvedValue({ workspaces: [{ ...offline, recovery: { state: "recovered" } }] });
  const check = vi.spyOn(api, "checkWorkspaceRecovery").mockResolvedValue({ workspaces: [{ ...blocked, recovery: { state: "checking" } }] });
  const open = vi.spyOn(api, "openWorkspace");
  const submit = vi.spyOn(api, "submit");
  mount();
  expect(await screen.findByText(/PID 42 is using this workspace/)).toBeVisible();
  expect(screen.getByText("Configured port 43123 is in use.")).toBeVisible();
  expect(screen.getByRole("button", { name: "Open workspace" })).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Check recovery again" }));
  expect(check).toHaveBeenCalledExactlyOnceWith(offline.root);
  expect(await screen.findByText("Checking for remaining workspace processes…")).toBeVisible();
  expect(await screen.findByText("Recovery check passed. You can open this workspace.", {}, { timeout: 3000 })).toBeVisible();
  expect(screen.getByRole("button", { name: "Open workspace" })).toBeEnabled();
  expect(open).not.toHaveBeenCalled();
  expect(submit).not.toHaveBeenCalled();
});

it("adds configuration only, without creating a session or starting services", async () => {
  const add = vi.spyOn(api, "addWorkspace").mockResolvedValue(offline);
  const open = vi.spyOn(api, "openWorkspace");
  const plan = vi.spyOn(api, "plan");
  mount();
  expect(screen.queryByRole("textbox", { name: "Workspace folder" })).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Add workspace…" }));
  expect(screen.getByRole("textbox", { name: "Workspace folder" })).toHaveFocus();
  await userEvent.type(screen.getByRole("textbox", { name: "Workspace folder" }), offline.root);
  await userEvent.type(screen.getByRole("textbox", { name: "Configuration file (optional)" }), "custom.yaml");
  await userEvent.click(screen.getByRole("button", { name: "Add workspace" }));
  expect(add).toHaveBeenCalledExactlyOnceWith(offline.root, "custom.yaml");
  expect(open).not.toHaveBeenCalled();
  expect(plan).not.toHaveBeenCalled();
  expect(screen.getByRole("textbox", { name: "Workspace folder" })).toHaveValue("");
});

it("opens the explicitly selected workspace session without submitting a start operation", async () => {
  const open = vi.spyOn(api, "openWorkspace").mockResolvedValue({ root: offline.root, session_id: "opened-session", workspace_id: "ws", pid: 10, protocol_version: 1 });
  const submit = vi.spyOn(api, "submit");
  mount();
  await userEvent.click(await screen.findByRole("button", { name: "Open workspace" }));
  expect(open).toHaveBeenCalledExactlyOnceWith(offline.root, offline.workspace);
  expect(submit).not.toHaveBeenCalled();
  expect(screen.getByTestId("route")).toHaveTextContent("/workspaces/opened-session");
});

it("blocks a repeated unknown workspace mutation until actual state is refreshed", async () => {
  const open = vi.spyOn(api, "openWorkspace").mockRejectedValue(new ApiFailure(0, "outcome_unknown", "The workspace may already be open."));
  mount();
  await userEvent.click(await screen.findByRole("button", { name: "Open workspace" }));
  expect(await screen.findByText("Workspace action outcome unknown")).toBeVisible();
  expect(screen.getByRole("button", { name: "Open workspace" })).toBeDisabled();
  expect(open).toHaveBeenCalledTimes(1);
  vi.mocked(api.workspaces).mockResolvedValue({ workspaces: [{ ...offline, state: "live", session: { root: offline.root, session_id: "retained", workspace_id: "ws", pid: 10, protocol_version: 1 } }] });
  await userEvent.click(screen.getByRole("button", { name: "Refresh catalogue" }));
  expect(await screen.findByRole("link", { name: "View session" })).toHaveAttribute("href", "/workspaces/retained");
  expect(open).toHaveBeenCalledTimes(1);
  expect(screen.queryByText("Workspace action outcome unknown")).not.toBeInTheDocument();
});

it("uses the native folder picker only inside the new desktop bundle", async () => {
  window.__STACKHARBOR_DESKTOP__ = { namespace: "personal" };
  const pick = vi.spyOn(desktop, "pickWorkspace").mockResolvedValue("/picked/workspace");
  mount();
  await userEvent.click(screen.getByRole("button", { name: "Add workspace…" }));
  await userEvent.click(screen.getByRole("button", { name: "Choose folder…" }));
  await waitFor(() => expect(screen.getByRole("textbox", { name: "Workspace folder" })).toHaveValue("/picked/workspace"));
  expect(pick).toHaveBeenCalledTimes(1);
});
