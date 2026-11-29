import { useId, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, actionableError, ApiFailure } from "../api/client";
import type { WorkspaceEntry } from "../api/types";
import { workspacePath } from "../routes";
import { Panel } from "../components/Panel";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Notice } from "../components/Notice";
import { Badge } from "../components/ui/badge";
import { desktop, isDesktop } from "./bridge";
import { matchesSearch } from "../lib/list-state";
import { usePreferences } from "../lib/preferences";
import { desktopMessage } from "./messages";
import { workspaceCatalogueQuery } from "./workspace-query";
import "./desktop.css";

const workspacesPerPage = 8;

function needsRecovery(item: WorkspaceEntry) {
  return item.state === "recovery_required" || item.state === "unknown";
}

export function WorkspaceCatalogue() {
  const { t } = usePreferences();
  const cache = useQueryClient();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const formId = useId();
  const [showAddForm, setShowAddForm] = useState(false);
  const [root, setRoot] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [unknownOutcome, setUnknownOutcome] = useState(false);
  const catalogue = useQuery(workspaceCatalogueQuery);
  const workspaces = catalogue.data?.workspaces ?? [];
  const firstNamespace = workspaces[0]?.namespace;
  const sharedNamespace = workspaces.every(item => item.namespace === firstNamespace) ? firstNamespace : undefined;
  const hasAutoDetectedConfig = workspaces.some(item => !item.workspace);
  const search = params.get("catalogueQuery") ?? "";
  const filtered = workspaces
    .filter(item => matchesSearch([item.root, item.workspace, t(item.state)].join(" "), search))
    .sort((left, right) => Number(needsRecovery(right)) - Number(needsRecovery(left)));
  const pageCount = Math.max(1, Math.ceil(filtered.length / workspacesPerPage));
  const requestedPage = Number(params.get("cataloguePage") ?? "1");
  const page = Number.isInteger(requestedPage) ? Math.min(pageCount, Math.max(1, requestedPage)) : 1;
  const firstIndex = (page - 1) * workspacesPerPage;
  const visible = filtered.slice(firstIndex, firstIndex + workspacesPerPage);

  function updateListing(query: string, nextPage = 1) {
    const next = new URLSearchParams(params);
    if (query) next.set("catalogueQuery", query);
    else next.delete("catalogueQuery");
    if (nextPage > 1) next.set("cataloguePage", String(nextPage));
    else next.delete("cataloguePage");
    setParams(next, { replace: true });
  }

  async function refresh() {
    const result = await catalogue.refetch();
    if (result.isSuccess) { setUnknownOutcome(false); setError(""); }
    void cache.invalidateQueries({ queryKey: ["inventory"] });
  }
  async function change(action: "add" | "open" | "check", item: { root: string; workspace?: string }) {
    if (pending || unknownOutcome) return;
    setPending(true); setError("");
    try {
      if (action === "check") {
        const checked = await api.checkWorkspaceRecovery(item.root);
        await cache.cancelQueries({ queryKey: workspaceCatalogueQuery.queryKey });
        cache.setQueryData(workspaceCatalogueQuery.queryKey, checked);
        return;
      }
      if (action === "add") { await api.addWorkspace(item.root, item.workspace); setRoot(""); setWorkspace(""); }
      else {
        const session = await api.openWorkspace(item.root, item.workspace);
        if (session.session_id) navigate(workspacePath(session.session_id));
      }
      void cache.invalidateQueries({ queryKey: ["workspaces"] });
      void cache.invalidateQueries({ queryKey: ["inventory"] });
    } catch (e) {
      setError(actionableError(e));
      setUnknownOutcome(e instanceof ApiFailure && e.code === "outcome_unknown");
    } finally { setPending(false); }
  }
  async function pick() {
    setError("");
    try { const path = await desktop.pickWorkspace(); if (path) setRoot(path); }
    catch (e) { setError(actionableError(e)); }
  }
  const summary = catalogue.isSuccess && (sharedNamespace || hasAutoDetectedConfig) ? (
    <dl className="workspace-catalogue-summary" aria-label={t("Catalogue information")}>
      {sharedNamespace ? <div><dt>{t("Namespace")}</dt><dd>{sharedNamespace}</dd></div> : null}
      {hasAutoDetectedConfig ? <div><dt>{t("Default configuration file")}</dt><dd>{t("Auto-detected")}</dd></div> : null}
    </dl>
  ) : null;
  const panel = <Panel as="section" className="desktop-section workspace-catalogue" aria-labelledby="workspace-catalogue-heading">
    <div className="section-heading">
      <h2 id="workspace-catalogue-heading">{t("Configured workspaces")}</h2>
      <div className="desktop-actions">
        <Button type="button" variant="outline" disabled={pending || catalogue.isFetching} onClick={() => void refresh()}>{t("Refresh catalogue")}</Button>
        <Button type="button" variant={catalogue.isSuccess && !workspaces.length ? "default" : "outline"} aria-expanded={showAddForm} aria-controls={formId} onClick={() => setShowAddForm(open => !open)}>
          {t(showAddForm ? "Hide workspace form" : "Add workspace…")}
        </Button>
      </div>
    </div>
    <div id={formId} hidden={!showAddForm}>
      {showAddForm ? <form className="workspace-catalogue-form" onSubmit={event => { event.preventDefault(); if (root.trim()) void change("add", { root: root.trim(), workspace: workspace.trim() || undefined }); }}>
        <p className="caption">{t("Add an existing configured folder to the catalogue. Open creates a session; services remain stopped until you explicitly start them.")}</p>
        <label>{t("Workspace folder")}<Input autoFocus value={root} disabled={pending || unknownOutcome} placeholder="/path/to/workspace" onChange={e => setRoot(e.target.value)} /></label>
        <label>{t("Configuration file (optional)")}<Input value={workspace} disabled={pending || unknownOutcome} placeholder="stackharbor.workspace.yaml" onChange={e => setWorkspace(e.target.value)} /></label>
        {isDesktop() ? <Button type="button" variant="outline" disabled={pending || unknownOutcome} onClick={() => void pick()}>{t("Choose folder…")}</Button> : null}
        <Button type="submit" disabled={!root.trim() || pending || unknownOutcome}>{t("Add workspace")}</Button>
      </form> : null}
    </div>
    <div className="workspace-catalogue-toolbar">
      <div className="workspace-catalogue-search">
        <Input type="search" id="workspace-catalogue-search" aria-label={t("Search configured workspaces")} placeholder={t("Search by name or path…")} value={search} onChange={event => updateListing(event.target.value)} />
        {search ? <Button type="button" variant="ghost" onClick={() => updateListing("")}>{t("Clear search")}</Button> : null}
      </div>
      {!catalogue.error && visible.length ? <nav className="desktop-actions" aria-label={t("Workspace catalogue pagination")}>
        <span className="caption" role="status">{filtered.length === 1
          ? t("1 workspace")
          : t("{first}–{last} of {total} workspaces", { first: firstIndex + 1, last: firstIndex + visible.length, total: filtered.length })}</span>
        {pageCount > 1 ? <>
          <Button type="button" variant="outline" disabled={page === 1} onClick={() => updateListing(search, page - 1)}>{t("Previous page")}</Button>
          <Button type="button" variant="outline" disabled={page === pageCount} onClick={() => updateListing(search, page + 1)}>{t("Next page")}</Button>
        </> : null}
      </nav> : null}
    </div>
    {error ? <Notice title={t(unknownOutcome ? "Workspace action outcome unknown" : "Workspace action failed")} danger><p>{desktopMessage(t, error)}</p>{unknownOutcome ? <p>{t("Refresh the catalogue and inspect the current sessions before repeating this action.")}</p> : null}</Notice> : null}
    {catalogue.isPending ? <p role="status">{t("Loading configured workspaces…")}</p>
      : catalogue.error ? <Notice title={t("Workspace catalogue unavailable")}><p>{t(actionableError(catalogue.error))}</p></Notice>
      : !workspaces.length ? <p>{t("No configured workspaces have been added.")}</p>
      : visible.length ? <ul className="workspace-catalogue-list">
          {visible.map(item => (
            <WorkspaceItem
              key={`${item.namespace}:${item.root}`}
              item={item}
              showNamespace={sharedNamespace === undefined}
              disabled={pending || unknownOutcome}
              onOpen={() => void change("open", item)}
              onCheck={() => void change("check", item)}
            />
          ))}
        </ul> : <p className="caption" role="status">{t("No configured workspaces match this search.")}</p>}
  </Panel>;
  return <>{summary}{panel}</>;
}
const recoveryMessages: Record<string, string> = {
  recorded_process_alive: "Recorded project process PID {pid} is still running.",
  process_identity_unknown: "The identity of recorded PID {pid} could not be verified.",
  workspace_process_present: "PID {pid} is using this workspace. Check that process before reopening.",
  port_in_use: "Configured port {port} is in use.",
  scope_unavailable: "The previous record lacks the workspace scope needed for automatic recovery.",
  boot_unverified: "The system reboot could not be verified.",
  same_boot: "The engine restarted during the same system boot. Review any surviving processes before reopening.",
  workspace_unavailable: "The workspace folder or a previously used directory is unavailable.",
  docker_unverified: "The previous configuration can affect Docker resources. Review the containers before confirming recovery.",
  task_unverified: "The previous task outcome needs review before reopening.",
  process_scan_unavailable: "The list of local processes could not be verified.",
  port_scan_unavailable: "The configured network ports could not be checked.",
  inspection_unavailable: "The recovery check could not finish.",
  workspace_busy: "The workspace session changed during the recovery check.",
  journal_write_failed: "The recovery result could not be saved.",
};

function WorkspaceItem({ item, showNamespace, disabled, onOpen, onCheck }: {
  item: WorkspaceEntry;
  showNamespace: boolean;
  disabled: boolean;
  onOpen: () => void;
  onCheck: () => void;
}) {
  const { t } = usePreferences();
  const pathId = useId();
  const name = item.root.split("/").filter(Boolean).at(-1) || item.root;
  const uncertain = needsRecovery(item);
  const recovery = item.recovery;
  const sessionId = item.session?.session_id;
  return (
    <li className="workspace-catalogue-item">
      <article className="workspace-catalogue-card">
        <header className="workspace-catalogue-identity">
          <div className="workspace-catalogue-title">
            <h3>{name}</h3>
            <Badge variant={uncertain ? "destructive" : sessionId ? "default" : "outline"}>{t(item.state)}</Badge>
          </div>
          <p id={pathId} className="workspace-catalogue-path">{item.root}</p>
        </header>
        {showNamespace || item.workspace ? (
          <dl className="workspace-catalogue-meta">
            {showNamespace ? <><dt>{t("Namespace")}</dt><dd>{item.namespace}</dd></> : null}
            {item.workspace ? <><dt>{t("Configuration file")}</dt><dd>{item.workspace}</dd></> : null}
          </dl>
        ) : null}
        {!recovery && item.issues?.length ? <ul>{item.issues.map((issue, i) => <li key={i}>{desktopMessage(t, issue)}</li>)}</ul> : null}
        {recovery?.state === "checking" ? <p role="status">{t("Checking for remaining workspace processes…")}</p> : null}
        {recovery?.state === "recovered" ? <p role="status">{t("Recovery check passed. You can open this workspace.")}</p> : null}
        {uncertain && recovery?.state === "blocked" ? <Notice title={t("Explicit recovery required")}>
          <ul>{recovery.findings?.map(({code, pid, port}, i) => <li key={`${code}:${i}`}>{t(recoveryMessages[code] ?? "The recovery check could not finish.", {pid: pid ?? "", port: port ?? ""})}</li>)}</ul>
        </Notice> : null}
        {uncertain && !recovery ? <Notice title={t("Explicit recovery required")}><p>{t("The previous process state could not be verified. Inspect and recover this workspace explicitly before opening it. StackHarbor will not adopt or restart its projects automatically.")}</p></Notice> : null}
        <footer className="desktop-actions">
          {sessionId ? <Button variant="outline" asChild><Link aria-describedby={pathId} to={workspacePath(sessionId)}>{t("View session")}</Link></Button> : null}
          {uncertain && recovery?.state === "blocked" ? <Button variant="outline" aria-describedby={pathId} disabled={disabled} onClick={onCheck}>{t("Check recovery again")}</Button> : null}
          <Button variant="outline" aria-describedby={pathId} disabled={disabled || uncertain || Boolean(sessionId)} onClick={onOpen}>{t("Open workspace")}</Button>
        </footer>
      </article>
    </li>
  );
}
