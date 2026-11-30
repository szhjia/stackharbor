import { useQueries } from "@tanstack/react-query";
import { ArrowLeft, Search, X } from "lucide-react";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { Link, Navigate, useLocation, useSearchParams } from "react-router";
import { sessionStale, terminalStates } from "../api/types";
import { CopyButton } from "../components/CopyButton";
import { AdminTable } from "../components/AdminTable";
import { DefinitionList } from "../components/DefinitionList";
import { Notice } from "../components/Notice";
import { Panel } from "../components/Panel";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { Input } from "../components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { useConsole } from "../layout/AppShell";
import { applicationKey, applicationPortLabel, applicationRows, workspaceLabels, type ApplicationRow } from "../lib/applications";
import { matchesSearch, nodeSearchText } from "../lib/list-state";
import { isAbnormalNodeState } from "../lib/node-state";
import { exactOperationQuery } from "../lib/operation-query";
import type { TrackedOperation } from "../lib/operation-tracking";
import { usePreferences } from "../lib/preferences";
import { useTablePagination } from "../lib/table-pagination";
import { useNow } from "../lib/use-now";
import { applicationListParams, applicationLogsPath, applicationPath, applicationSelection, operationPath, workspacePath } from "../routes";

const statusFilters = [
  ["all", "All applications"],
  ["active", "Started applications"],
  ["issues", "Needs attention"],
] as const;
const terminalCommand = "stackharbor --root /path/to/workspace";

function triggerID(key: string, panel: string) {
  return `application-${panel}-${encodeURIComponent(key)}`;
}

function portTone(status: string) {
  if (status === "owned") return "listening";
  if (status === "external") return "external";
  return "neutral";
}

function applicationStateLabel(row: ApplicationRow) {
  if (!row.fresh) return row.session.available ? "Waiting for a fresh observation" : "State unknown";
  return row.state === "ready" ? "Ready" : row.state;
}

function ApplicationState({row}: {row: ApplicationRow}) {
  const {t: tr, language} = usePreferences();
  const observed = Date.parse(row.session.snapshot?.observed_at ?? "");
  const variant = !row.fresh ? "secondary" : isAbnormalNodeState(row.state) ? "destructive" : row.active ? "default" : "secondary";
  return <div className="application-state">
    <Badge variant={variant}>{tr(applicationStateLabel(row))}</Badge>
    {!row.fresh && Number.isFinite(observed) ? <time className="caption" dateTime={row.session.snapshot?.observed_at}>
      {tr("Last observed {time}", {time: new Date(observed).toLocaleTimeString(language)})}
    </time> : null}
  </div>;
}

function ApplicationPorts({row}: {row: ApplicationRow}) {
  const {t: tr} = usePreferences();
  return row.node.ports.length ? <ul className="application-ports">
    {row.node.ports.map(port => <li key={port.port} data-tone={row.fresh ? portTone(port.status) : "neutral"}>
      <strong className="mono">:{port.port}</strong>
      <span>{tr(row.fresh ? applicationPortLabel(port, row.node.ownership) : "Last observed")}</span>
    </li>)}
  </ul> : <span className="caption">{tr(row.fresh ? "No ports observed" : "Unknown")}</span>;
}

function ApplicationDetails({row, planning}: {row: ApplicationRow; planning: boolean}) {
  const {t: tr} = usePreferences();
  const {requestPlans} = useConsole();
  const {session, node} = row;
  const sessionID = session.identity.session_id;
  return <>
    <DefinitionList items={[
      {label: tr("State"), value: <ApplicationState row={row} />},
      {label: tr("Workspace"), value: <Link to={workspacePath(sessionID)}>{session.root}</Link>},
      {label: tr("Node ID"), value: node.id, mono: true},
      {label: tr("Ownership"), value: tr(node.ownership)},
      ...(node.reason ? [{label: tr("Reason"), value: node.reason}] : []),
      {label: tr("Dependencies"), value: node.depends_on.join(", ") || tr("None")},
    ]} />
    <div className="application-port-details">
      <h3>{tr(row.fresh ? "Ports" : "Last observed ports")}</h3>
      {!node.ports.length ? <p className="caption">{tr(row.fresh ? "No ports observed" : "Unknown")}</p> : null}
      {node.ports.map(port => <div className="application-port-detail" key={port.port}>
        <div>
          <strong className="mono">:{port.port}</strong>{" "}{tr(applicationPortLabel(port, node.ownership))}
          {port.reason ? <p className="caption">{port.reason}</p> : null}
        </div>
        {row.canReviewPort && port.status === "external" ? <Button size="sm" variant="outline" aria-disabled={planning || undefined}
          onClick={() => { if (!planning) void requestPlans([{session, action: "release", targets: [node.id], port: port.port}]); }}>
          {tr("Review port {port}", {port: port.port})}
        </Button> : null}
      </div>)}
    </div>
    <Button variant="outline" asChild><Link to={`/resources?${new URLSearchParams({session: sessionID, q: node.id})}`}>{tr("Runtime diagnostics")}</Link></Button>
  </>;
}

export function ApplicationsPage() {
  const {t: tr, language} = usePreferences();
  const {data, sessions, status, inventoryUnavailable, planning, requestPlans, tracked, unknownApplicationTargets, applicationLogReturn} = useConsole();
  const [params, setParams] = useSearchParams();
  const {key: locationKey, state: logReturn} = useLocation();
  const selection = applicationSelection(params);
  const scope = params.get("scope") ?? "";
  const filter = params.get("q") ?? "";
  const statusFilter = statusFilters.find(([value]) => value === params.get("status"))?.[0] ?? "all";
  const scopedSession = sessions.find(session => session.identity.session_id === scope);
  const bulk = Boolean(scopedSession) && params.get("bulk") === "1";
  const [checked, setChecked] = useState<{scope: string; keys: Set<string>}>();
  const now = useNow();
  const applicationList = useRef<HTMLDivElement>(null);
  const panelHeading = useRef<HTMLHeadingElement>(null);
  const priorTrigger = useRef<string | undefined>(undefined);
  const listScroll = useRef<{window: number; table: number} | undefined>(undefined);
  const labels = useMemo(() => workspaceLabels(sessions), [sessions]);
  const rows = useMemo(() => applicationRows(sessions, now, inventoryUnavailable, language, labels), [sessions, now, inventoryUnavailable, language, labels]);
  const selectedKey = selection ? applicationKey(selection.session, selection.target) : undefined;
  const selectedRow = rows.find(row => row.key === selectedKey);
  const panelTrigger = selection && selectedKey ? triggerID(selectedKey, selection.panel) : undefined;
  const logTrigger = logReturn?.logSession && logReturn?.logTarget
    ? triggerID(applicationKey(logReturn.logSession, logReturn.logTarget), "logs") : applicationLogReturn
      ? triggerID(applicationKey(applicationLogReturn.session, applicationLogReturn.target), "logs") : undefined;
  const scoped = scope ? rows.filter(row => row.session.identity.session_id === scope) : rows;
  const visible = scoped.filter(row =>
    (statusFilter !== "active" || row.active) &&
    (statusFilter !== "issues" || row.issue) &&
    matchesSearch([
      nodeSearchText(row.node, tr), row.session.root, tr(applicationStateLabel(row)),
      ...row.node.ports.map(port => `:${port.port} ${tr(applicationPortLabel(port, row.node.ownership))}`),
    ].join(" "), filter));
  const {pagination, offset} = useTablePagination(visible.length, !inventoryUnavailable);

  const byTarget = new Map<string, TrackedOperation>();
  for (const operation of tracked) {
    for (const target of operation.applicationTargets ?? []) byTarget.set(applicationKey(operation.session_id, target), operation);
  }
  const rowOperations = [...new Set(rows.flatMap(row => {
    const operation = byTarget.get(row.key);
    return operation ? [operation] : [];
  }))];
  const queries = useQueries({queries: rowOperations.map(operation => exactOperationQuery(operation, sessions, status === "Live"))});
  const byOperation = new Map(rowOperations.map((operation, index) => [operation, queries[index]]));
  const selected = bulk && checked?.scope === scope ? scoped.filter(row => checked.keys.has(row.key)) : [];
  const bulkActions = selected[0]?.actions.filter(action =>
    selected.every(row => row.actions.includes(action) && !isPending(row))) ?? [];
  const selectionHidden = selected.filter(row => !visible.includes(row)).length;
  const visibleSessions = scope ? sessions.filter(session => session.identity.session_id === scope) : sessions;
  const hasUnavailableSessions = visibleSessions.some(session =>
    !session.available || sessionStale(session, now) || session.identity.protocol_version !== 1);
  const diagnostics = visibleSessions.filter(session => session.snapshot?.diagnostics.some(item => item.severity === "error"));
  const emptyTitle = scope && !scopedSession ? "This session ended or disappeared"
    : inventoryUnavailable || hasUnavailableSessions ? "Application states unavailable"
    : filter.trim() ? "No matching applications"
    : sessions.length && statusFilter === "issues" ? "No applications need attention"
    : sessions.length && statusFilter === "active" ? "No started applications"
    : "No applications in view";

  function isPending(row: ApplicationRow) {
    const operation = byTarget.get(row.key);
    const state = operation && byOperation.get(operation)?.data?.state;
    return state === "queued" || state === "running";
  }

  function updateQuery(key: string, value: string) {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    next.delete("page");
    if (key === "scope") {
      next.delete("bulk");
      setChecked(undefined);
    }
    setParams(key === "scope" && value && selection?.session !== value ? applicationListParams(next) : next, {replace: true});
  }

  function detailsPath(row: ApplicationRow) {
    const next = new URLSearchParams(params);
    next.set("session", row.session.identity.session_id);
    next.set("target", row.node.id);
    next.set("panel", "details");
    return applicationPath(next);
  }

  function logsPath(row: ApplicationRow) {
    return applicationLogsPath(row.session.identity.session_id, row.node.id, params);
  }

  function closePanel() {
    setParams(applicationListParams(params), {replace: true});
  }

  function rememberScroll() {
    if (!selection) listScroll.current = {
      window: window.scrollY,
      table: applicationList.current?.querySelector(".admin-table-scroll")?.scrollTop ?? 0,
    };
  }

  function toggle(row: ApplicationRow, enabled: boolean) {
    setChecked(previous => {
      const keys = new Set(previous?.scope === scope ? previous.keys : []);
      if (enabled) keys.add(row.key);
      else keys.delete(row.key);
      return {scope, keys};
    });
  }

  useLayoutEffect(() => {
    if (panelTrigger) {
      panelHeading.current?.focus({preventScroll: true});
      if (!priorTrigger.current && applicationList.current?.offsetWidth === 0) {
        panelHeading.current?.scrollIntoView?.({block: "nearest"});
      }
    } else if (priorTrigger.current) {
      if (listScroll.current) {
        if (window.scrollY !== listScroll.current.window) {
          window.scrollTo({top: listScroll.current.window, behavior: "instant"});
        }
        const scroller = applicationList.current?.querySelector(".admin-table-scroll");
        if (scroller) scroller.scrollTop = listScroll.current.table;
      }
      listScroll.current = undefined;
      const trigger = document.getElementById(priorTrigger.current);
      (trigger ?? applicationList.current)?.focus({preventScroll: true});
    }
    priorTrigger.current = panelTrigger;
  }, [panelTrigger]);

  useLayoutEffect(() => {
    if (!logTrigger) return;
    const link = document.getElementById(logTrigger);
    (link ?? applicationList.current)?.focus({preventScroll: true});
    link?.scrollIntoView?.({block: "nearest"});
  }, [logTrigger]);

  if (selection?.panel === "logs")
    return <Navigate to={applicationLogsPath(selection.session, selection.target, params)} replace />;

  const filters = <>
    {sessions.length || filter ? <div className="applications-toolbar">
      <div className="application-search">
        <Search aria-hidden="true" />
        <Input type="search" aria-label={tr("Search applications")} placeholder={tr("Application, workspace or port")}
          value={filter} onChange={event => updateQuery("q", event.target.value)} />
        {filter ? <Button variant="ghost" size="icon-sm" aria-label={tr("Clear search")} onClick={() => updateQuery("q", "")}><X /></Button> : null}
      </div>
      <Select value={scope || "all"} onValueChange={value => updateQuery("scope", value === "all" ? "" : value)}>
        <SelectTrigger aria-label={tr("Filter by workspace")}><SelectValue /></SelectTrigger>
        <SelectContent><SelectGroup>
          <SelectItem value="all">{tr("All workspaces")}</SelectItem>
          {scope && !scopedSession && scope !== "all" ? <SelectItem value={scope}>{tr("Session unavailable")}</SelectItem> : null}
          {[...sessions].sort((a, b) => a.root.localeCompare(b.root, language)).map(session =>
            <SelectItem key={session.identity.session_id} value={session.identity.session_id} title={session.root}>
              {labels.get(session.identity.session_id)}
            </SelectItem>)}
        </SelectGroup></SelectContent>
      </Select>
      <div className="application-status-filters" role="group" aria-label={tr("Filter by application state")}>
        {statusFilters.map(([value, label]) => <Button key={value} size="sm" variant={statusFilter === value ? "secondary" : "ghost"}
          aria-pressed={statusFilter === value} onClick={() => updateQuery("status", value === "all" ? "" : value)}>
          {tr(label)}
        </Button>)}
      </div>
    </div> : null}
    {bulk ? <div className="application-bulk">
      <strong>{tr("{count} applications selected", {count: selected.length})}</strong>
      {selectionHidden ? <span className="caption">{tr("{count} selected outside this filter", {count: selectionHidden})}</span> : null}
      {bulkActions.map(action => <Button key={action} size="sm" variant="outline" aria-disabled={planning || undefined}
        onClick={() => { if (!planning && scopedSession) void requestPlans([{session: scopedSession, action, targets: selected.map(row => row.node.id)}]); }}>
        {tr("{action} selected", {action: tr(action)})}
      </Button>)}
      {selected.length ? <Button variant="ghost" size="sm" onClick={() => setChecked(undefined)}>{tr("Clear selection")}</Button> : null}
      <Button size="sm" variant="ghost" asChild><Link to={workspacePath(scope)}>{tr("Back to session")}</Link></Button>
    </div> : null}
  </>;

  return <section className="route-page applications-page">
    {inventoryUnavailable ? <Notice title={tr("Application states unavailable")}>
      {tr("Showing the last available observations. Refresh to check current state.")}
    </Notice> : null}
    {diagnostics.length ? <Notice title={tr("Workspaces report diagnostics")}>
      <ul className="application-diagnostics">
        {diagnostics.map(session => <li key={session.identity.session_id}>
          <Link to={workspacePath(session.identity.session_id)}>{labels.get(session.identity.session_id)}</Link>
        </li>)}
      </ul>
    </Notice> : null}

    <div className="applications-layout" data-panel-open={Boolean(selection) || undefined}>
      <div className="applications-list" ref={applicationList} tabIndex={-1}>
        <AdminTable className="application-table" role="table" label={tr("Applications")} pagination={pagination} fill
          filters={filters}
          empty={!visible.length && <div className="applications-empty">
            <h2>{tr(emptyTitle)}</h2>
            {!sessions.length && !inventoryUnavailable && !scope ? <>
              <p>{tr("Open a workspace to see its applications.")}</p>
              <Button variant="outline" asChild><Link to="/workspaces">{tr("Workspaces")}</Link></Button>
              {!data.capabilities?.includes("workspace_catalogue") ? <div className="onboarding-command"><code>{terminalCommand}</code><CopyButton value={terminalCommand} label="Copy command" /></div> : null}
            </> : null}
          </div>}>

          {visible.length ? <>
            <TableHeader role="rowgroup">
              <TableRow role="row">
                {bulk ? <TableHead scope="col" role="columnheader">{tr("Select")}</TableHead> : null}
                <TableHead scope="col" role="columnheader">{tr("Application name")}</TableHead>
                <TableHead scope="col" role="columnheader">{tr("State")}</TableHead>
                <TableHead scope="col" role="columnheader">{tr("Ports")}</TableHead>
                <TableHead scope="col" role="columnheader">{tr("Web controls")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody role="rowgroup">
              {visible.slice(offset, offset + pagination.size).map(row => {
                const operation = byTarget.get(row.key);
                const query = operation && byOperation.get(operation);
                const uncertainSubmission = unknownApplicationTargets.has(row.key);
                const verifying = uncertainSubmission || Boolean(query?.isError && !terminalStates.has(query.data?.state ?? ""));
                const result = verifying ? "Operation outcome unknown" : query?.data?.state;
                const busy = planning || isPending(row);
                const controls = row.actions.filter(action => !(row.active && action === "start") && !(row.state === "stopped" && action === "restart"));
                const primaryActions = controls.length ? controls : row.actions;
                return <TableRow key={row.key} role="row" data-selected={selectedKey === row.key || undefined}>
                  {bulk ? <TableCell role="cell" className="application-check">
                    <Checkbox aria-label={tr("Select {name}", {name: row.node.id})} checked={selected.includes(row)}
                      disabled={!row.actions.length && !selected.includes(row)} onCheckedChange={value => toggle(row, value === true)} />
                  </TableCell> : null}
                  <TableCell role="cell" className="application-name">
                    <Link id={triggerID(row.key, "details")} aria-current={selectedKey === row.key ? "true" : undefined}
                      to={detailsPath(row)} onClick={rememberScroll}>{row.name}</Link>
                    <small className="caption" title={row.session.root}>{row.workspace}</small>
                  </TableCell>
                  <TableCell role="cell" className="application-state-cell"><ApplicationState row={row} /></TableCell>
                  <TableCell role="cell" className="application-port-cell"><ApplicationPorts row={row} /></TableCell>
                  <TableCell role="cell" className="application-controls">
                    <div className="application-actions">
                      {primaryActions.map(action => <Button key={action} size="sm" variant="outline" aria-disabled={busy || undefined}
                        data-focus-key={`${row.key}/${action}`}
                        onClick={() => { if (!busy) void requestPlans([{session: row.session, action, targets: [row.node.id]}]); }}>
                        {tr(action[0].toUpperCase() + action.slice(1))}
                      </Button>)}
                      {!row.actions.length ? <span className="caption">{tr(row.control ?? "No available control")}</span> : null}
                      <Button size="sm" variant="ghost" asChild>
                        <Link id={triggerID(row.key, "logs")} aria-label={tr("Logs for {name}", {name: row.name})}
                          to={logsPath(row)} state={{applicationListKey: locationKey}}>{tr("Logs")}</Link>
                      </Button>
                    </div>
                    {result && result !== "succeeded" ? <p className="application-operation caption" role="status">
                      {verifying ? tr(result) : tr("Operation {state}", {state: tr(result)})}{" "}
                      <Link to={operation && !uncertainSubmission ? operationPath(operation.session_id, operation.id) : "/operations"}>
                        {tr("Inspect operations")}
                      </Link>
                    </p> : null}
                  </TableCell>
                </TableRow>;
              })}
            </TableBody>
          </> : null}
        </AdminTable>
      </div>

      {selection ? <Panel as="section" role="complementary" className="application-pane" aria-labelledby="application-pane-title">
        <header className="application-pane-header">
          <div>
            <h2 id="application-pane-title" ref={panelHeading} tabIndex={-1}>{selectedRow?.name ?? selection.target}</h2>
            {selectedRow ? <p className="caption">{selectedRow.workspace}</p> : null}
          </div>
          <Button size="sm" variant="ghost" className="application-panel-close" onClick={closePanel}>
            <ArrowLeft aria-hidden="true" />{tr("Back to applications")}
          </Button>
        </header>
        {!selectedRow ? <Notice title={tr(sessions.some(session => session.identity.session_id === selection.session)
          ? "Application unavailable" : "This session ended or disappeared")}>{tr("Select an application in a current workspace.")}</Notice>
          : <>
            <Button size="sm" variant="outline" asChild><Link to={logsPath(selectedRow)}>{tr("Logs")}</Link></Button>
            <ApplicationDetails row={selectedRow} planning={planning} />
          </>}
      </Panel> : null}
    </div>
  </section>;
}
