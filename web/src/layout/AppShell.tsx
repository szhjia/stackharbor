import { usePreferences } from "../lib/preferences";
import { Link, matchRoutes, Outlet, useLocation, useNavigate, useNavigationType, useOutletContext, useSearchParams } from "react-router";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import brandMark from "../assets/stackharbor-favicon.png";
import { applicationListParams, applicationPath, consoleRoutes, workspacePath } from "../routes";
import { api, ApiFailure, actionableError, newKey } from "../api/client";
import { controllable, type Inventory, type Node, type Session } from "../api/types";
import { useEvents } from "../api/events";
import type { ActionRequest } from "../pages/WorkspaceDetail";
import { PlanDialog, type Planned } from "../components/PlanDialog";
import { Notice } from "../components/Notice";
import { Button } from "../components/ui/button";
import { Skeleton } from "../components/ui/skeleton";
import { Sidebar } from "./Sidebar";
import { AppHeader } from "./AppHeader";
import { AppContent } from "./AppContent";
import { readTrackedOperations, rememberTrackedOperations, type TrackedOperation } from "../lib/operation-tracking";
import { operationKey } from "../lib/operation-query";
import { applicationKey, workspaceName } from "../lib/applications";
import { useApplicationOperationNotifications, useConsoleNotifications } from "../lib/console-notifications";
import { workspaceCatalogueQuery } from "../desktop/workspace-query";
import { isDesktop } from "../desktop/bridge";

export interface ConsoleContext {
  data: Inventory;
  sessions: Session[];
  current?: Session;
  sessionID?: string;
  status: string;
  inventoryUnavailable: boolean;
  planning: boolean;
  requestPlans: (requests: ActionRequest[]) => Promise<void>;
  tracked: TrackedOperation[];
  unknownApplicationTargets: ReadonlySet<string>;
  setError: (error: string) => void;
  tab: string;
  logTarget?: string;
  logApplication?: Node;
  applicationLogReturn?: {session: string; target: string};
  onTabChange: (tab: string) => void;
  onTargetChange: (target: string) => void;
}
export function useConsole() {
  return useOutletContext<ConsoleContext>();
}
export function AppShell() {
  const {t: tr} = usePreferences();
  const navigate = useNavigate();
  const route = useLocation();
  const navigationType = useNavigationType();
  const matched = matchRoutes(consoleRoutes, route)?.at(-1);
  const page = matched?.route.handle.page ?? "Page not found";
  const tab = matched?.route.handle.tab ?? "session";
  const sessionID = matched?.params.sessionID;
  const isApplicationLogs = page === "Applications" && tab === "logs";
  const [search, setSearch] = useSearchParams();
  const logTarget = sessionID && tab === "logs"
    ? isApplicationLogs ? matched?.params.target : search.get("target") ?? ""
    : undefined;
  const logSource = useRef<{key: string; session: string; target: string} | undefined>(undefined);
  const listKey = route.state?.applicationListKey;
  const source = logSource.current;
  const applicationLogReturn = route.pathname === "/" && navigationType === "POP" && source?.key === route.key
    ? source : undefined;
  useLayoutEffect(() => {
    if (!isApplicationLogs) return;
    logSource.current = typeof listKey === "string" && sessionID && logTarget
      ? {key: listKey, session: sessionID, target: logTarget} : undefined;
  }, [isApplicationLogs, listKey, sessionID, logTarget]);
  const cache = useQueryClient();
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => {
    try { return localStorage.getItem("stackharbor.sidebar-collapsed") === "true"; }
    catch { return false; }
  });
  function toggleSidebar() {
    const next = !sidebarCollapsed;
    setSidebarCollapsed(next);
    try { localStorage.setItem("stackharbor.sidebar-collapsed", String(next)); }
    catch { /* Layout remains usable when browser storage is unavailable. */ }
  }
  const [auth, setAuth] = useState<"pending" | "ready" | "expired">("pending");
  const [authError, setAuthError] = useState("");
  const authStarted = useRef(false);
  const [plans, setPlans] = useState<Planned[]>();
  const [planFromApplications, setPlanFromApplications] = useState(false);
  const [planning, setPlanning] = useState(false);
  const planningRef = useRef(false);
  const [error, setError] = useState("");
  const [results, setResults] = useState<string[]>([]);
  const [tracked, setTracked] = useState(readTrackedOperations);
  const [unknownApplicationTargets, setUnknownApplicationTargets] = useState<Set<string>>(() => new Set());
  useEffect(() => rememberTrackedOperations(tracked), [tracked]);
  useEffect(() => {
    if (authStarted.current) return;
    authStarted.current = true;
    void api
      .bootstrap(new URL(location.href), (path) =>
        navigate(path, {replace: true}),
      )
      .then(() => setAuth("ready"))
      .catch((e) => {
        setAuthError(actionableError(e));
        setAuth("expired");
      });
  }, []);
  const inventory = useQuery({
    queryKey: ["inventory"],
    queryFn: () => api.inventory(),
    enabled: auth === "ready",
    retry: (n, e) => !(e instanceof ApiFailure && e.status === 401) && n < 2,
    refetchInterval: 3000,
  });
  const expire = useCallback(() => {
    setAuth("expired");
    setAuthError(
      "Local connection could not be restored. Try connecting again.",
    );
    cache.clear();
  }, [cache]);
  useEffect(() => {
    if (inventory.error instanceof ApiFailure && inventory.error.status === 401)
      expire();
  }, [inventory.error, expire]);
  const data = inventory.data;
  const inventoryUnavailable = Boolean(inventory.error || data?.collection_error);
  const catalogue = useQuery({
    ...workspaceCatalogueQuery,
    enabled: auth === "ready" && (isDesktop() || data?.capabilities?.includes("workspace_catalogue") === true),
  });
  const recoveryCount = catalogue.data?.workspaces.filter(item => item.state === "recovery_required" && item.recovery?.state !== "checking").length ?? 0;
  const sessions = data?.sessions ?? [];
  const current = sessions.find((s) => s.identity.session_id === sessionID);
  const logApplication = isApplicationLogs ? current?.snapshot?.nodes.find(node => node.kind === "service" && node.id === logTarget) : undefined;
  const logSelection = sessionID && logTarget !== undefined && (!isApplicationLogs || (logApplication && current?.identity.capabilities.includes("logs")))
    ? {session: sessionID, target: logTarget} : undefined;
  const status = useEvents(auth === "ready", data?.event_cursor, logSelection, expire);
  const notifyOnApplicationCompletion = useApplicationOperationNotifications(sessions, status === "Live", tr, navigate);
  const applicationName = logApplication && (logApplication.name || logApplication.id);
  useEffect(() => {
    const workspace = current && workspaceName(current.root);
    const section = tab === "session" ? "" : `${tr(tab[0].toUpperCase() + tab.slice(1))} · `;
    const title = isApplicationLogs ? applicationName ? tr("Logs for {name}", {name: applicationName}) : tr("Logs")
      : workspace ? section + workspace : tr(page);
    document.title = `${title} · StackHarbor`;
  }, [page, current?.root, tab, tr, isApplicationLogs, applicationName]);
  useEffect(() => {
    if (route.pathname !== "/" || (!route.state?.logTarget && !applicationLogReturn))
      document.getElementById("main")?.scrollIntoView?.({block: "start"});
  }, [route.pathname]);
  const requestPlans = useCallback(async (requests: ActionRequest[]) => {
    if (planningRef.current || requests.length === 0) return;
    planningRef.current = true;
    setPlanning(true);
    setError("");
    setResults([]);
    try {
      if (inventoryUnavailable || requests.some((r) => !controllable(r.session)))
        throw new Error("Refresh this session before planning.");
      const out = await Promise.allSettled(
        requests.map(async (r) => ({
          root: r.session.root,
          port: r.port,
          plan: await api.plan(
            r.session.identity.session_id,
            r.action,
            r.targets,
            r.port,
          ),
        })),
      );
      const valid: Planned[] = [];
      const failures: string[] = [];
      out.forEach((r, i) => {
        if (r.status === "fulfilled") valid.push(r.value);
        else
          failures.push(
            requests[i].session.root + ": " + actionableError(r.reason),
          );
      });
      if (failures.length) setError(failures.join(" · "));
      if (valid.length) {
        setPlanFromApplications(page === "Applications");
        setPlans(valid);
      }
    } catch (e) {
      setError(actionableError(e));
    } finally {
      planningRef.current = false;
      setPlanning(false);
    }
  }, [inventoryUnavailable, page]);
  async function submit() {
    if (!plans) return;
    const outcomes = await Promise.allSettled(
      plans.map(async (p) => {
        const {session_id: session, targets} = p.plan;
        let op;
        try {
          op = await api.submit(p.plan, newKey(p.plan));
        } catch (cause) {
          if (planFromApplications && cause instanceof ApiFailure && cause.code === "outcome_unknown") {
            setUnknownApplicationTargets(previous => new Set([...previous, ...targets.map(target => applicationKey(session, target))]));
          }
          throw cause;
        }
        if (planFromApplications) {
          setUnknownApplicationTargets(previous => {
            const next = new Set(previous);
            for (const target of targets) next.delete(applicationKey(session, target));
            return next;
          });
          cache.setQueryData(operationKey(op.session_id, op.id), op);
          notifyOnApplicationCompletion({session_id: op.session_id, id: op.id});
        }
        setTracked((old) => [
          ...old.filter((t) => t.id !== op.id || t.session_id !== op.session_id),
          { session_id: op.session_id, id: op.id, ...(planFromApplications ? {applicationTargets: targets} : {}) },
        ].slice(-100));
        return p.root + ": operation " + op.id + " accepted (" + op.state + ")";
      }),
    );
    const lines = outcomes.map((r, i) =>
      r.status === "fulfilled"
        ? r.value
        : plans[i].root + ": " + actionableError(r.reason),
    );
    if (!planFromApplications) setResults(lines);
    void cache.invalidateQueries({ queryKey: ["operations"] });
    void cache.invalidateQueries({ queryKey: ["inventory"] });
    if (outcomes.some((r) => r.status === "rejected")) {
      throw new Error(
        "Some requests require attention. Each session outcome is listed below. " +
          lines.join(" · "),
      );
    }
    if (!planFromApplications) navigate("/operations");
  }
  useConsoleNotifications({
    error,
    results,
    collectionError: data?.collection_error?.message,
    partial: page !== "Applications" && data?.partial && !data.collection_error,
    inventoryError: inventory.error ? actionableError(inventory.error) : "",
    tr,
    setError,
    setResults,
    navigate,
  });
  if (auth !== "ready")
    return (
      <main className="auth-page">
        <img src={brandMark} alt="" className="auth-mark" />
        <h1>{tr("StackHarbor")}</h1>
        {auth === "pending" ? (
          <>
            <p>{tr("Connecting to local control…")}</p>
            <Skeleton className="h-8 w-64" />
          </>
        ) : (
          <Notice title={tr("Local connection unavailable")} danger>
            <p>{tr(authError)}</p>
            <p>{tr("Keep")}{" "}<code>stackharbor web</code>{" "}{tr("running in your terminal.")}{" "}</p>
            <Button onClick={() => {
              setAuth("pending");
              void api.session().then(() => setAuth("ready")).catch((e) => {
                setAuthError(actionableError(e));
                setAuth("expired");
              });
            }}>{tr("Connect again")}</Button>
          </Notice>
        )}
      </main>
    );
  const context: ConsoleContext | undefined = data ? {
    data, sessions, current, sessionID, status, inventoryUnavailable,
    planning, requestPlans, tracked, unknownApplicationTargets, setError, tab, logTarget, logApplication, applicationLogReturn,
    onTabChange: (next) => { if (sessionID) navigate(workspacePath(sessionID, next)); },
    onTargetChange: (target) => setSearch(target ? {target} : {}, {replace: true}),
  } : undefined;
  return (
    <div className={sidebarCollapsed ? "console sidebar-collapsed" : "console"}>
      <a className="skip-link" href="#app-content">{tr("Skip to content")}</a>
      <Sidebar page={page} collapsed={sidebarCollapsed} />
      <main id="main" className="main">
        <AppHeader sidebarCollapsed={sidebarCollapsed} onToggleSidebar={toggleSidebar} page={page} sessionID={sessionID}
          workspace={current && workspaceName(current.root)} tab={tab} applicationName={applicationName} applicationList={isApplicationLogs && sessionID && logTarget ? {
            to: applicationPath(applicationListParams(search)), state: {logSession: sessionID, logTarget},
          } : undefined}
          status={status} refreshing={inventory.isFetching} onRefresh={() => void inventory.refetch()} />
        <AppContent>
          {page !== "Workspaces" && recoveryCount > 0 ? <Notice title={tr("Workspaces awaiting recovery: {count}", {count: recoveryCount})}>
            <Button variant="outline" asChild><Link to="/workspaces">{tr("View workspace recovery")}</Link></Button>
          </Notice> : null}
          {page === "Settings" ? <Outlet /> : !context && inventory.error ? (
            <Notice title={tr("Inventory unavailable")}>
              <p>{tr(actionableError(inventory.error))}</p>
              <Button variant="outline" disabled={inventory.isFetching} onClick={() => void inventory.refetch()}>{tr("Retry observation")}</Button>
            </Notice>
          ) : !context ? (
            <section aria-label={tr("Loading inventory")}>
              <Skeleton className="h-20 w-full" />
              <p>{tr("Waiting for the first successful inventory refresh…")}</p>
            </section>
          ) : <Outlet context={context} />}
          {planning ? <p role="status">{tr("Planning against current session identities…")}</p> : null}
        </AppContent>
        {plans ? <PlanDialog plans={plans} onSubmit={submit} onClose={() => setPlans(undefined)} onInspectOperations={() => { setPlans(undefined); navigate("/operations"); }} /> : null}
      </main>
    </div>
  );
}
