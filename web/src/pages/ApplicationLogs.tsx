import { useLayoutEffect, useRef } from "react";
import { Link } from "react-router";
import { Notice } from "../components/Notice";
import { Panel } from "../components/Panel";
import { SessionLogs } from "../components/SessionLogs";
import { useConsole } from "../layout/AppShell";
import { usePreferences } from "../lib/preferences";
import { workspacePath } from "../routes";

export function ApplicationLogsPage() {
  const {t: tr} = usePreferences();
  const {current, sessionID, logTarget, logApplication, status} = useConsole();
  const content = useRef<HTMLElement>(null);
  const label = logApplication ? tr("Logs for {name}", {name: logApplication.name || logApplication.id}) : tr("Logs");
  useLayoutEffect(() => { content.current?.focus({preventScroll: true}); }, [sessionID, logTarget]);

  return <section className="route-page application-logs-page" aria-label={label} ref={content} tabIndex={-1}>
    {current ? <p className="caption wrap-anywhere">{tr("Workspace")}{" "}
      <Link className="underline underline-offset-2" to={workspacePath(current.identity.session_id)}>{current.root}</Link>
    </p> : null}
    {!current || !logApplication ? <Notice title={tr(current ? "Application unavailable" : "This session ended or disappeared")}>
      {tr("Select an application in a current workspace.")}
    </Notice> : !current.identity.capabilities.includes("logs") ? <Notice title={tr("Logs unavailable")}>
      {tr("This session does not provide logs.")}
    </Notice> : <Panel as="section" className="application-log-content">
      {logApplication.ownership === "external" ? <p className="caption">{tr("For observed services, only output retained by this session appears here.")}</p> : null}
      <SessionLogs session={current.identity.session_id} target={logApplication.id} connected={status === "Live" && current.available} />
    </Panel>}
  </section>;
}
