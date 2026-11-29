import { usePreferences } from "../lib/preferences";
import { Link, Navigate, useSearchParams } from "react-router";
import { useQuery } from "@tanstack/react-query";
import { useConsole } from "../layout/AppShell";
import { Workspaces } from "./Workspaces";
import { Resources } from "./Resources";
import { Operations } from "./Operations";
import { WorkspaceDetail } from "./WorkspaceDetail";
import { Notice } from "../components/Notice";
import { useNow } from "../lib/use-now";
import { WorkspaceCatalogue } from "../desktop/WorkspaceCatalogue";
import { workspaceCatalogueQuery } from "../desktop/workspace-query";
import { isDesktop } from "../desktop/bridge";
import { applicationLogsPath, applicationPath, workspacePath } from "../routes";
import { Button } from "../components/ui/button";

export function WorkspacesPage() {
  const {t: tr} = usePreferences();
  const {sessions, data} = useConsole();
  const now = useNow();
  const hasCatalogue = isDesktop() || data.capabilities?.includes("workspace_catalogue") === true;
  const catalogue = useQuery({...workspaceCatalogueQuery, enabled: hasCatalogue});
  const listed = new Set(catalogue.data?.workspaces.flatMap(item => item.session ? [item.session.session_id] : []));
  const terminalSessions = hasCatalogue && catalogue.isPending ? [] : sessions.filter(session => !listed.has(session.identity.session_id));
  return <section className="route-page">
    {hasCatalogue ? <WorkspaceCatalogue /> : null}
    {terminalSessions.length ? <section className="workspace-sessions" aria-labelledby="terminal-session-title">
      <h2 id="terminal-session-title">{tr("Terminal sessions")}</h2>
      <Workspaces sessions={terminalSessions} now={now} fill={!hasCatalogue} />
    </section> : !hasCatalogue ? <p className="caption">{tr("Start a foreground workspace with stackharbor to see its live session.")}</p> : null}
  </section>;
}
export function WorkspacePage() {
  const {t: tr} = usePreferences();
  const [search] = useSearchParams();
  const {current, sessionID, status, inventoryUnavailable, requestPlans, tab, logTarget, onTabChange, onTargetChange} = useConsole();
  const now = useNow();
  if (current && sessionID) {
    const oldFilter = search.get("q");
    if (tab === "session" && oldFilter) return <Navigate to={applicationPath({scope: sessionID, q: oldFilter})} replace />;
    if (tab === "logs" && logTarget && current.snapshot?.nodes.some(node => node.kind === "service" && node.id === logTarget))
      return <Navigate to={applicationLogsPath(sessionID, logTarget, new URLSearchParams({scope: sessionID}))} replace />;
    if (tab === "resources") {
      const query = new URLSearchParams(search);
      query.set("session", sessionID);
      return <Navigate to={`/resources?${query}`} replace />;
    }
  }
  return (
    <section className="route-page">
      {current ? (
        <WorkspaceDetail
          key={sessionID}
          session={current}
          now={now}
          connected={status === "Live"}
          inventoryUnavailable={inventoryUnavailable}
          onPlan={requestPlans}
          tab={tab}
          target={logTarget ?? ""}
          onTabChange={onTabChange}
          onTargetChange={onTargetChange}
        />
      ) : (
        <Notice title={tr("This session ended or disappeared")}>{tr("Session")}{" "}{sessionID}{" "}{tr("is no longer discovered. Select a current session explicitly; old operation outcomes remain in Operations.")}{" "}</Notice>
      )}
    </section>
  );
}

export function ResourcesPage() {
  const {t: tr} = usePreferences();
  const [params] = useSearchParams();
  const {data, sessions} = useConsole();
  const session = params.get("session");
  const current = sessions.find(item => item.identity.session_id === session);
  const resources = session ? data.resources.filter(resource => resource.references.some(ref => ref.session_id === session)) : data.resources;
  return <section className="route-page">
    {session ? <div className="diagnostic-scope">
      {current ? <Link to={workspacePath(session)}>{current.root}</Link> : <span>{tr("This session ended or disappeared")}</span>}
      <Button size="sm" variant="outline" asChild><Link to="/resources">{tr("All resources")}</Link></Button>
    </div> : null}
    <Resources resources={resources} sessions={sessions} />
  </section>;
}
export function OperationsPage() {
  const {sessions, tracked, status, setError} = useConsole();
  return <Operations sessions={sessions} tracked={tracked} connected={status === "Live"} onError={setError} />;
}
export function NotFoundPage() {
  const {t: tr} = usePreferences();
  return <Notice title={tr("Page not found")}>{tr("This address does not match a console page.")}{" "}<Link to="/">{tr("View applications")}</Link></Notice>;
}
