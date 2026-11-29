import userEvent from "@testing-library/user-event";
import { beforeEach, it, expect, vi } from "vitest";
import { act, render, screen, fireEvent, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { App } from "../App";
import { api, ApiFailure } from "../api/client";
import { initializePreferences } from "../lib/preferences";
import type { Inventory, Node, Session } from "../api/types";

const identity = { session_id: "exact", workspace_id: "workspace", protocol_version: 1, capabilities: ["logs"] };
const fixture: Session = {
  identity, root: "/owned/fixture", pid: 123, available: true, stale: false,
  started_at: new Date().toISOString(), last_seen: new Date().toISOString(),
  snapshot: { identity, revision: 1, observed_at: new Date().toISOString(), nodes: [], processes: [], containers: [], diagnostics: [] },
};
const total = { count: 0, known_memory_count: 0, known_cpu_count: 0, memory_bytes: null, cpu_percent: null, partial: false, sampled_at: null };
beforeEach(() => {
  Element.prototype.scrollIntoView = vi.fn();
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  localStorage.clear();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
  vi.stubGlobal("EventSource", class { addEventListener() {} close() {} });
  vi.spyOn(api, "bootstrap").mockResolvedValue({ csrf: "c", expires_at: "2099" });
  vi.spyOn(api, "inventory").mockResolvedValue({ sessions: [fixture], resources: [], totals: { processes: total, containers: total }, partial: false, collected_at: new Date().toISOString(), event_cursor: "event:1" } satisfies Inventory);
  vi.spyOn(api, "logs").mockResolvedValue({ session_id: "exact", target: "app/api", entries: [], gap: false, dropped: 0, reset: false, next_cursor: 0, cursor: "0" });
});
it("sidebar toggle preserves navigation and remembers the layout after remount", async () => {
  const view = mount("/");
  const collapse = await screen.findByRole("button", {name: "Collapse sidebar"});
  expect(collapse).toHaveAttribute("aria-expanded", "true");
  await userEvent.click(collapse);
  expect(screen.getByRole("button", {name: "Expand sidebar"})).toHaveAttribute("aria-expanded", "false");
  expect(document.querySelector(".console")).toHaveClass("sidebar-collapsed");
  const workspaces = within(document.getElementById("app-sidebar")!).getByRole("link", {name: "Workspaces"});
  await userEvent.click(workspaces);
  expect(await screen.findByRole("heading", {name: "Workspaces"})).toBeVisible();
  expect(workspaces).toHaveAttribute("title", "Workspaces");
  expect(screen.getByRole("button", {name: "Expand sidebar"})).toBeVisible();
  view.unmount();
  mount("/resources");
  await userEvent.click(await screen.findByRole("button", {name: "Expand sidebar"}));
  expect(document.querySelector(".console")).not.toHaveClass("sidebar-collapsed");
  expect(localStorage.getItem("stackharbor.sidebar-collapsed")).toBe("false");
});
function mount(path: string) {
  history.replaceState(null, "", path);
  return render(<QueryClientProvider client={new QueryClient({defaultOptions: {queries: {retry: false}}})}><App /></QueryClientProvider>);
}
const appNode: Node = {
  id: "app/api", name: "API", project_id: "app", kind: "service", state: "running", reason: "",
  ownership: "session", allowed_actions: ["start", "stop", "restart"], depends_on: [], resource_refs: ["process:1", "process:2"],
  metric: {known: false, partial: false, rss_bytes: null, cpu_percent: null, uptime_millis: null, sampled_at: null}, ports: [],
};
const boundPort = (port: number, status = "owned") => ({port, status, reason: "", resource_refs: []});
const withNodes = (nodes: Node[], base = fixture): Session => ({
  ...base, snapshot: {...base.snapshot!, identity: base.identity, observed_at: new Date().toISOString(), nodes},
});
async function applications() {
  return screen.findByRole("table", {name: "Applications"});
}
function observe(sessions: Session[]) {
  vi.mocked(api.inventory).mockResolvedValue({sessions, resources: [], totals: {processes: total, containers: total},
    partial: false, collected_at: new Date().toISOString(), event_cursor: "event:1"});
}
it("finds an application by actual port and keeps same names in different sessions independent", async () => {
  const left = withNodes([{...appNode, readiness_checked: true, ports: [boundPort(8080)]}]);
  const right = withNodes([{...appNode, state: "stopped", ports: [boundPort(8081, "free")]}], {
    ...fixture, root: "/other/fixture", identity: {...identity, session_id: "other"},
  });
  observe([left, right]);
  mount("/");
  const table = await applications();
  expect(within(table).getAllByRole("link", {name: "API"})).toHaveLength(2);
  expect(within(table).getByText("Ready")).toBeVisible();
  expect(within(table).getByText("Listening")).toBeVisible();
  expect(within(table).getByText("Configured, free")).toBeVisible();
  fireEvent.change(screen.getByRole("searchbox", {name: "Search applications"}), {target: {value: "8081"}});
  const row = within(table).getByRole("link", {name: "API"}).closest("tr")!;
  expect(within(row).getByText(right.root)).toBeVisible();
  expect(within(row).getByRole("button", {name: "Start"})).toBeEnabled();
  expect(within(row).queryByRole("button", {name: "Restart"})).not.toBeInTheDocument();
  expect(new URLSearchParams(location.search).get("q")).toBe("8081");
  for (const value of ["all", "default"]) {
    fireEvent.change(screen.getByRole("searchbox"), {target: {value}});
    expect(new URLSearchParams(location.search).get("q")).toBe(value);
  }
});
it("shows only an inline waiting state for a stale session and keeps conflicts distinct from observe-only", async () => {
  const current = withNodes([
    {...appNode, state: "stopped", ports: [boundPort(8080, "external")]},
    {...appNode, id: "app/observed", name: "Observed", ownership: "external", allowed_actions: [], ports: [boundPort(5432, "external")]},
  ]);
  const stale = withNodes([{...appNode, name: "Previously active", ports: [boundPort(8082)]}], {
    ...fixture, root: "/stale/fixture", identity: {...identity, session_id: "stale"}, stale: true,
  });
  observe([current, stale]);
  mount("/");
  const table = await applications();
  expect(within(table).getByText("Observe only")).toBeVisible();
  expect(within(table).getByText("External listener")).toBeVisible();
  const unknown = within(table).getByRole("link", {name: "Previously active"}).closest("tr")!;
  expect(within(unknown).getByText("Waiting for a fresh observation")).toBeVisible();
  expect(within(unknown).getByText("Last observed", {exact: true})).toBeVisible();
  expect(within(unknown).getByText("Control unavailable")).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", {name: "Needs attention"}));
  expect(within(table).getByText("Externally occupied")).toBeVisible();
  expect(within(table).queryByRole("link", {name: "Observed"})).not.toBeInTheDocument();
});
it("redirects legacy service logs to a standalone page and returns to the focused row by breadcrumb", async () => {
  observe([withNodes([appNode])]);
  mount("/workspaces/exact/logs?target=app%2Fapi");
  const page = await screen.findByRole("region", {name: "Logs for API"});
  expect(new URLSearchParams(location.search).get("scope")).toBe("exact");
  expect(location.pathname).toBe("/applications/exact/app%2Fapi/logs");
  expect(page).toHaveFocus();
  expect(within(page).queryByRole("heading", {level: 1})).not.toBeInTheDocument();
  expect(screen.queryByRole("table", {name: "Applications"})).not.toBeInTheDocument();
  await waitFor(() => expect(api.logs).toHaveBeenLastCalledWith("exact", "app/api", ""));
  const breadcrumb = within(screen.getByRole("navigation", {name: "Breadcrumb"}));
  expect(breadcrumb.getByRole("link", {name: "API · Logs"})).toHaveAttribute("aria-current", "page");
  await userEvent.click(breadcrumb.getByRole("link", {name: "Applications"}));
  expect(await screen.findByRole("link", {name: "Logs for API"})).toHaveFocus();
  expect(new URLSearchParams(location.search).get("scope")).toBe("exact");
  expect(new URLSearchParams(location.search).has("target")).toBe(false);
});
it("reports unavailable application logs separately from an empty log stream", async () => {
  observe([withNodes([appNode])]);
  vi.mocked(api.logs).mockRejectedValue(new ApiFailure(503, "unavailable", "The log session is unreachable."));
  mount("/?session=exact&target=app%2Fapi&panel=logs");
  expect(await screen.findByRole("region", {name: "Logs for API"})).toBeVisible();
  expect(location.pathname).toBe("/applications/exact/app%2Fapi/logs");
  expect(await screen.findByText("Logs unavailable")).toBeVisible();
  expect(screen.queryByText("No output yet")).not.toBeInTheDocument();
});
it("does not fall back to another application when a standalone log target is unknown", async () => {
  observe([withNodes([appNode])]);
  mount("/applications/exact/app%2Fmissing/logs");
  expect(await screen.findByText("Application unavailable")).toBeVisible();
  expect(api.logs).not.toHaveBeenCalled();
});
it("explains empty application filters beside the existing filter buttons", async () => {
  observe([withNodes([{...appNode, state: "stopped"}])]);
  mount("/");
  await applications();
  await userEvent.click(screen.getByRole("button", {name: "Needs attention"}));
  expect(screen.getByRole("heading", {name: "No applications need attention"})).toBeVisible();
  expect(screen.queryByRole("button", {name: "Clear filters"})).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", {name: "Started applications"}));
  expect(screen.getByRole("heading", {name: "No started applications"})).toBeVisible();
  await userEvent.click(screen.getByRole("button", {name: "All applications"}));
  expect(await applications()).toBeVisible();
});
it("preserves the selected application and exposes unknown outcomes without resubmission", async () => {
  observe([withNodes([appNode])]);
  const plan = vi.spyOn(api, "plan").mockResolvedValue({
    id: "review", session_id: "exact", action: "restart", targets: [appNode.id], affected: [appNode.id],
    expires_at: "2099-01-01T00:00:00Z", fingerprint: "review", warnings: [],
  });
  const submit = vi.spyOn(api, "submit").mockRejectedValue(new ApiFailure(0, "outcome_unknown", "Request outcome unknown"));
  mount("/?q=API&session=exact&target=app%2Fapi&panel=details");
  await userEvent.click(await screen.findByRole("button", {name: "Restart"}));
  expect(plan).toHaveBeenCalledExactlyOnceWith("exact", "restart", [appNode.id], undefined);
  await userEvent.click(await screen.findByRole("button", {name: "Confirm restart"}));
  expect(await within(screen.getByRole("dialog")).findByText(/Request outcome unknown/)).toBeVisible();
  expect(screen.getByRole("button", {name: "Confirm restart"})).toBeDisabled();
  await userEvent.keyboard("{Escape}");
  expect(screen.getByText(/Operation outcome unknown/)).toBeVisible();
  expect(screen.getByRole("complementary", {name: "API"})).toBeVisible();
  expect(new URLSearchParams(location.search).get("q")).toBe("API");
  expect(submit).toHaveBeenCalledTimes(1);
});
it("requests review of the selected application's occupied port", async () => {
  const conflict = {...appNode, allowed_actions: ["start", "release"], state: "stopped", ports: [boundPort(5102, "external")]};
  observe([withNodes([conflict])]);
  const plan = vi.spyOn(api, "plan").mockResolvedValue({
    id: "release", session_id: "exact", action: "release", targets: [appNode.id], affected: [appNode.id],
    expires_at: "2099-01-01T00:00:00Z", fingerprint: "release", warnings: [],
  });
  mount("/");
  await userEvent.click(await screen.findByRole("link", {name: "API"}));
  const detail = screen.getByRole("complementary", {name: "API"});
  await userEvent.click(within(detail).getByRole("button", {name: "Review port 5102"}));
  expect(plan).toHaveBeenCalledExactlyOnceWith("exact", "release", [appNode.id], 5102);
  expect(await screen.findByRole("dialog")).toBeVisible();
});
it("keeps filtered bulk selections within the exact session", async () => {
  const secondNode = {...appNode, id: "app/web", name: "Web", ports: [boundPort(5102)]};
  observe([withNodes([appNode, secondNode]), withNodes([appNode], {
    ...fixture, root: "/other", identity: {...identity, session_id: "other"},
  })]);
  const plan = vi.spyOn(api, "plan").mockResolvedValue({
    id: "batch", session_id: "exact", action: "restart", targets: [appNode.id], affected: [appNode.id],
    expires_at: "2099-01-01T00:00:00Z", fingerprint: "batch", warnings: [],
  });
  mount("/?scope=exact&bulk=1");
  expect(within(await applications()).getAllByRole("checkbox")).toHaveLength(2);
  await userEvent.click(screen.getByRole("checkbox", {name: "Select app/api"}));
  await userEvent.click(screen.getByRole("checkbox", {name: "Select app/web"}));
  fireEvent.change(screen.getByRole("searchbox"), {target: {value: "5102"}});
  expect(screen.getByText("1 selected outside this filter")).toBeVisible();
  await userEvent.click(screen.getByRole("button", {name: "restart selected"}));
  expect(plan).toHaveBeenCalledExactlyOnceWith("exact", "restart", [appNode.id, secondNode.id], undefined);
});
it("keeps diagnostics deep links addressable from session management and out of primary navigation", async () => {
  mount("/workspaces/exact/resources?q=123&kind=process");
  expect(await screen.findByRole("heading", {name: "Runtime diagnostics"})).toBeVisible();
  expect(location.pathname).toBe("/resources");
  expect(new URLSearchParams(location.search).get("session")).toBe("exact");
  expect(new URLSearchParams(location.search).get("q")).toBe("123");
  expect(within(document.getElementById("app-sidebar")!).queryByRole("link", {name: "Runtime diagnostics"})).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("link", {name: "/owned/fixture"}));
  expect(await screen.findByRole("button", {name: "Close session"})).toBeVisible();
  expect(screen.getByRole("link", {name: "Runtime diagnostics"})).toHaveAttribute("href", "/resources?session=exact");
});
it("restores a legacy service search with its exact session and supports back and forward", async () => {
  observe([withNodes([appNode])]);
  mount("/workspaces/exact?q=app%2Fapi");
  await applications();
  expect(new URLSearchParams(location.search).get("scope")).toBe("exact");
  expect(screen.getByRole("searchbox")).toHaveValue("app/api");
  await userEvent.click(screen.getByRole("link", {name: "Logs for API"}));
  expect(await screen.findByRole("region", {name: "Logs for API"})).toBeVisible();
  expect(location.pathname).toBe("/applications/exact/app%2Fapi/logs");
  history.back();
  expect(await applications()).toBeVisible();
  expect(screen.getByRole("searchbox")).toHaveValue("app/api");
  history.forward();
  expect(await screen.findByRole("region", {name: "Logs for API"})).toBeVisible();
});
it("unknown routes and ended sessions never silently render another session", async () => {
  const view = mount("/not-a-page");
  expect(await screen.findByRole("heading", {name: "Page not found"})).toBeVisible();
  view.unmount();
  mount("/workspaces/ended/logs");
  expect(await screen.findByText("This session ended or disappeared")).toBeVisible();
  expect(screen.getAllByRole("link", {name: "Workspaces"}).every(link => link.getAttribute("href") === "/workspaces")).toBe(true);
});

async function choosePreference(name: string, value: string) {
  await userEvent.click(await screen.findByRole("combobox", {name}));
  const option = value === "zh-CN" ? "中文" : value === "en" ? "English"
    : value === "system" ? /^(Follow system|跟随系统)$/
    : value === "dark" ? /^(Dark|深色)$/ : value === "light" ? /^(Light|浅色)$/
    : value === "sm" ? /^(Small \(12px\)|小（12px）)$/
    : value === "md" ? /^(Medium \(13px\)|中（13px）)$/ : /^(Large \(14px\)|大（14px）)$/;
  await userEvent.click(screen.getByRole("option", {name: option}));
}
it("settings lives in the sidebar footer, works collapsed and persists preferences", async () => {
  const view = mount("/");
  await userEvent.click(await screen.findByRole("button", {name: "Collapse sidebar"}));
  const settings = screen.getByRole("link", {name: "Settings"});
  expect(settings.closest("footer")).toHaveClass("sidebar-footer");
  expect(settings).toHaveAttribute("title", "Settings");
  await userEvent.click(settings);
  expect(location.pathname).toBe("/settings");
  await waitFor(() => expect(settings).toHaveAttribute("aria-current", "page"));
  const settingsContent = await screen.findByRole("region", {name: "Settings"});
  expect(within(settingsContent).queryByRole("heading", {name: "General"})).not.toBeInTheDocument();
  await choosePreference("Interface language", "zh-CN");
  expect(screen.getByRole("heading", {name: "设置", level: 1})).toBeVisible();
  expect(screen.getByRole("link", {name: "工作区"})).toBeVisible();
  expect(document.documentElement.lang).toBe("zh-CN");
  expect(document.title).toBe("设置 · StackHarbor");
  await choosePreference("外观", "dark");
  expect(document.documentElement).toHaveClass("dark");
  expect(document.documentElement.style.colorScheme).toBe("dark");
  expect(screen.getByRole("combobox", {name: "文字大小"})).toHaveTextContent("小（12px）");
  expect(document.documentElement).toHaveAttribute("data-font-size", "sm");
  await choosePreference("文字大小", "lg");
  expect(document.documentElement).toHaveAttribute("data-font-size", "lg");
  view.unmount();
  mount("/settings");
  expect(await screen.findByRole("combobox", {name: "界面语言"})).toHaveTextContent("中文");
  expect(screen.getByRole("combobox", {name: "外观"})).toHaveTextContent("深色");
  expect(screen.getByRole("combobox", {name: "文字大小"})).toHaveTextContent("大（14px）");
  expect(localStorage.getItem("stackharbor.language")).toBe("zh-CN");
  expect(localStorage.getItem("stackharbor.theme")).toBe("dark");
  expect(localStorage.getItem("stackharbor.font-size")).toBe("lg");
  await choosePreference("界面语言", "en");
  await choosePreference("Appearance", "light");
  await choosePreference("Text size", "md");
  expect(document.documentElement).toHaveAttribute("data-font-size", "md");
  expect(document.documentElement).not.toHaveClass("dark");
  expect(document.documentElement.lang).toBe("en");
});
it("Chinese selection updates destination tables while workspace identities stay unchanged", async () => {
  mount("/settings");
  await choosePreference("Interface language", "zh-CN");
  await userEvent.click(screen.getByRole("link", {name: "工作区"}));
  expect(await screen.findByRole("columnheader", {name: "状态"})).toBeVisible();
  expect(screen.getByRole("link", {name: "/owned/fixture"})).toHaveAttribute("href", "/workspaces/exact");
  expect(screen.getByRole("textbox", {name: "筛选工作区"})).toHaveAttribute("placeholder", "查找工作区…");
  await userEvent.hover(screen.getByRole("button", {name: "会话详情: exact"}));
  expect(await screen.findByText("最近观测")).toBeVisible();
});
it("settings can be opened directly before the inventory is available", async () => {
  vi.mocked(api.inventory).mockImplementation(() => new Promise(() => {}));
  mount("/settings");
  expect(await screen.findByRole("combobox", {name: "Appearance"})).toBeVisible();
  expect(screen.queryByText("Waiting for the first successful inventory refresh…")).not.toBeInTheDocument();
});
it("follows system appearance from first paint and updates only while selected", async () => {
  let dark = true;
  const listeners = new Set<(event: {matches: boolean}) => void>();
  const media = {
    get matches() { return dark; },
    addEventListener: vi.fn((_event: string, listener: (event: {matches: boolean}) => void) => listeners.add(listener)),
    removeEventListener: vi.fn((_event: string, listener: (event: {matches: boolean}) => void) => listeners.delete(listener)),
  } as unknown as MediaQueryList;
  vi.stubGlobal("matchMedia", vi.fn(() => media));
  try {
    initializePreferences();
    expect(document.documentElement).toHaveClass("dark");
    expect(document.documentElement.style.colorScheme).toBe("dark");
    const view = mount("/settings");
    expect(await screen.findByRole("combobox", {name: "Appearance"})).toHaveTextContent("Follow system");
    expect(localStorage.getItem("stackharbor.theme")).toBeNull();
    act(() => { dark = false; listeners.forEach(listener => listener({matches: dark})); });
    expect(document.documentElement).not.toHaveClass("dark");
    expect(document.documentElement.style.colorScheme).toBe("light");
    await choosePreference("Appearance", "light");
    act(() => { dark = true; listeners.forEach(listener => listener({matches: dark})); });
    expect(document.documentElement).not.toHaveClass("dark");
    await choosePreference("Appearance", "system");
    expect(document.documentElement).toHaveClass("dark");
    expect(localStorage.getItem("stackharbor.theme")).toBe("system");
    view.unmount();
    expect(listeners.size).toBe(0);
    mount("/settings");
    expect(await screen.findByRole("combobox", {name: "Appearance"})).toHaveTextContent("Follow system");
  } finally {
    vi.unstubAllGlobals();
  }
});
it("invalid stored preferences fall back safely and unavailable storage does not block switching", async () => {
  localStorage.setItem("stackharbor.language", "invalid");
  localStorage.setItem("stackharbor.theme", "invalid");
  localStorage.setItem("stackharbor.font-size", "invalid");
  mount("/settings");
  expect(await screen.findByRole("combobox", {name: "Interface language"})).toHaveTextContent("English");
  expect(screen.getByRole("combobox", {name: "Appearance"})).toHaveTextContent("Follow system");
  expect(screen.getByRole("combobox", {name: "Text size"})).toHaveTextContent("Small (12px)");
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("Storage unavailable"); });
  await choosePreference("Interface language", "zh-CN");
  await choosePreference("外观", "dark");
  await choosePreference("文字大小", "md");
  expect(document.documentElement).toHaveClass("dark");
  expect(document.documentElement).toHaveAttribute("data-font-size", "md");
  expect(screen.getByRole("heading", {name: "设置", level: 1})).toBeVisible();
});
