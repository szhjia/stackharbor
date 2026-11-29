export function workspacePath(sessionID: string, tab = "session", target = "") {
  const path = `/workspaces/${encodeURIComponent(sessionID)}${tab === "session" ? "" : "/" + tab}`;
  return target ? path + "?" + new URLSearchParams({target}) : path;
}

export function applicationPath(params: Record<string, string> | URLSearchParams = {}) {
  const query = new URLSearchParams(params).toString();
  return query ? "/?" + query : "/";
}

export function applicationListParams(params: URLSearchParams) {
  const next = new URLSearchParams(params);
  for (const key of ["session", "target", "panel"]) next.delete(key);
  return next;
}

export function applicationLogsPath(session: string, target: string, params?: URLSearchParams) {
  const path = `/applications/${encodeURIComponent(session)}/${encodeURIComponent(target)}/logs`;
  const query = params && applicationListParams(params).toString();
  return query ? `${path}?${query}` : path;
}

export function applicationSelection(params: URLSearchParams) {
  const session = params.get("session");
  const target = params.get("target");
  const panel = params.get("panel");
  return session && target && (panel === "details" || panel === "logs") ? {session, target, panel} : undefined;
}

export function operationPath(session: string, operation: string) {
  return "/operations?" + new URLSearchParams({session, operation, q: operation});
}

export const consoleRoutes = [
  {path: "/", handle: {page: "Applications", tab: "session"}},
  {path: "/applications/:sessionID/:target/logs", handle: {page: "Applications", tab: "logs"}},
  {path: "/workspaces", handle: {page: "Workspaces", tab: "session"}},
  {path: "/resources", handle: {page: "Runtime diagnostics", tab: "session"}},
  {path: "/settings", handle: {page: "Settings", tab: "session"}},
  {path: "/operations", handle: {page: "Operations", tab: "session"}},
  {path: "/workspaces/:sessionID", handle: {page: "Workspaces", tab: "session"}},
  ...["tasks", "dependencies", "resources", "logs"].map((tab) => ({path: `/workspaces/:sessionID/${tab}`, handle: {page: "Workspaces", tab}})),
  {path: "*", handle: {page: "Page not found", tab: "session"}},
];
