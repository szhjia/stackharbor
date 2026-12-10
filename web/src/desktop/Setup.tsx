import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useLocation } from "react-router";
import { Panel } from "../components/Panel";
import { Notice } from "../components/Notice";
import { Button } from "../components/ui/button";
import { Dialog, DialogTrigger, DialogClose, DialogContent, DialogTitle, DialogDescription, DialogFooter } from "../components/ui/dialog";
import { usePreferences } from "../lib/preferences";
import { desktop, isDesktop, type DesktopAgreement, type SetupOptions, type SetupStatus } from "./bridge";
import { desktopMessage } from "./messages";
import "./desktop.css";

const errorText = (error: unknown) => error instanceof Error ? error.message : typeof error === "string" ? error : "Desktop integration could not be verified.";
const ready = (status: SetupStatus) => status.complete && status.agreement.accepted;
const DesktopContext = createContext<{ status: SetupStatus; update: (status: SetupStatus) => void } | undefined>(undefined);

export function DesktopGate({ children }: { children: ReactNode }) {
  const { t } = usePreferences();
  const [status, setStatus] = useState<SetupStatus>();
  const [error, setError] = useState("");
  async function reload() {
    setError("");
    try { setStatus(await desktop.status()); } catch (e) { setError(errorText(e)); }
  }
  useEffect(() => { if (isDesktop()) void reload(); }, []);
  if (!isDesktop()) return children;
  if (status && (ready(status) || status.can_open)) return <DesktopContext.Provider value={{ status, update: setStatus }}>{children}</DesktopContext.Provider>;
  return <main className="desktop-setup-page">
    {status ? <SetupPanel status={status} statusError={error} onComplete={setStatus} onRefresh={reload} />
      : <Panel className="desktop-section"><h1>{t("StackHarbor desktop setup")}</h1>
        {error ? <Notice title={t("Desktop status unavailable")} danger><p>{desktopMessage(t, error)}</p><Button onClick={() => void reload()}>{t("Check again")}</Button></Notice>
          : <p role="status">{t("Checking installed integrations…")}</p>}
      </Panel>}
  </main>;
}

function StatusDetails({ status, summary = false, actions = false, showFacts = true }: {
  status: SetupStatus;
  summary?: boolean;
  actions?: boolean;
  showFacts?: boolean;
}) {
  const { t } = usePreferences();
  const loginState = [...new Set([t(status.autostart.enabled ? "Enabled" : "Off"), desktopMessage(t, status.autostart.status)])].join(" · ");
  const needsApproval = ["requiresApproval", "requires_approval"].includes(status.background.status)
    || ["requiresApproval", "requires_approval"].includes(status.autostart.status);
  return <div className="desktop-status">
    {showFacts && <dl className="desktop-facts">
      <dt>{t("Application")}</dt><dd>{status.installed_path || t("Not installed in Applications")} · {status.version === "preview" ? t("Preview") : status.version}</dd>
      <dt>{t("Command line")}</dt><dd><code>{status.cli_path}</code></dd>
      <dt>{t("Agent skill")}</dt><dd><code>{status.skill_path}</code></dd>
      <dt>{t("Managed PATH blocks")}</dt><dd>{t(status.path_blocks_written ? "Written" : "Not fully written")}</dd>
      <dt>{t("PATH in a login shell")}</dt><dd>{t("Verify in a new login shell with")} <code>command -v stackharbor</code>.</dd>
      <dt>{t("Background engine")}</dt><dd>{desktopMessage(t, status.background.status)}</dd>
      <dt>{t("Login startup")}</dt><dd>{loginState}</dd>
    </dl>}
    {status.restored_paths?.length ? <Notice title={t("Restored desktop integrations")}><ul>{status.restored_paths.map(path => <li key={path}><code>{path}</code></li>)}</ul></Notice> : null}
    {needsApproval ? <Notice title={t("Approval required")}><p>{t("Allow StackHarbor in System Settings → General → Login Items & Extensions, then check the status again.")}</p></Notice> : null}
    {["disabled", "not_registered", "notRegistered"].includes(status.background.status) ? <Notice title={t("Background engine unavailable")}><p>{t("Enable StackHarbor in System Settings → General → Login Items & Extensions. Use Repair integrations if registration is missing.")}</p></Notice> : null}
    {summary ? (!status.complete ? <Notice title={t(status.cli_update_pending ? "CLI update available" : "Desktop integrations need attention")}><p>{t("Open Repair integrations to see what needs attention.")}</p></Notice> : null) : <>
      {status.upgrade_blocked && <Notice title={t("CLI update is waiting for running projects")}><p>{t("Finish any pending operations and stop your projects before updating the CLI. You can close this dialog and return to your workspaces.")}</p></Notice>}
      {status.conflicts.length ? <Notice title={t("Existing files require attention")} danger><ul>{status.conflicts.map((conflict) => <li key={conflict.path}><code>{conflict.path}</code>: {desktopMessage(t, conflict.reason)}</li>)}</ul>{actions && <p>{t("Conflicting entries are preserved unless you explicitly choose backed-up migration below.")}</p>}</Notice> : null}
      {status.issues.length ? <Notice title={t("Integration issues")} danger><ul>{status.issues.map((issue, i) => <li key={i}>{desktopMessage(t, issue)}</li>)}</ul></Notice> : null}
    </>}
  </div>;
}

export function SetupPanel({ status, onComplete, onRefresh, preview = false, onCancel, statusError, checking = false }: {
  status: SetupStatus;
  onComplete: (status: SetupStatus) => void;
  onRefresh: () => void;
  preview?: boolean;
  onCancel?: () => void;
  statusError?: string;
  checking?: boolean;
}) {
  const { t, language } = usePreferences();
  const [agreement, setAgreement] = useState<DesktopAgreement>();
  const [agreementOpen, setAgreementOpen] = useState(false);
  const [agreementAccepted, setAgreementAccepted] = useState(true);
  const [cliAccepted, setCliAccepted] = useState(true);
  const [skillAccepted, setSkillAccepted] = useState(true);
  const [autoStart, setAutoStart] = useState(status.autostart.enabled);
  const [configurePath, setConfigurePath] = useState(true);
  const [approvedConflicts, setApprovedConflicts] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [needsInspection, setNeedsInspection] = useState(false);
  const pathTargets = configurePath ? status.path_targets : null;
  const pathPreviewReady = !configurePath || !!pathTargets;
  const repair = !!onCancel;
  const conflictKey = JSON.stringify(status.conflicts);
  const migrateConflicts = status.conflicts.length > 0 && approvedConflicts === conflictKey;
  const submitBlocked = checking || !!status.upgrade_blocked || (repair && (!!statusError || (status.conflicts.length > 0 && !migrateConflicts)));
  const description = t("StackHarbor installs its command line and agent skill in your user account. Opening a workspace does not start its services.");
  useEffect(() => { setNeedsInspection(false); }, [status]);
  async function loadAgreement() {
    setError("");
    setAgreement(undefined);
    try {
      const next = preview ? previewAgreement : await desktop.agreement();
      if (typeof next.text !== "string" || !next.text || typeof next.text_zh_cn !== "string" || !next.text_zh_cn) throw new Error("The complete installation agreement is unavailable.");
      setAgreement(next);
    }
    catch (e) { setError(errorText(e)); }
  }
  useEffect(() => { void loadAgreement(); }, [preview]);
  async function install() {
    if (!agreement || !agreementAccepted || !cliAccepted || !skillAccepted || !pathPreviewReady || preview || busy || needsInspection || submitBlocked) return;
    setBusy(true);
    setError("");
    const options: SetupOptions = { acceptAgreement: true, agreementHash: agreement.hash, autoStart, pathTargets, migrateConflicts };
    try { onComplete(await desktop.setup(options)); }
    catch (e) { setNeedsInspection(true); setError(errorText(e)); }
    finally { setBusy(false); }
  }
  const fields = <>
    {preview ? <Notice title={t("Browser preview")}><p>{t("This page shows sample setup states. Installation and system actions are unavailable in a browser.")}</p></Notice> : null}
    <StatusDetails status={status} actions showFacts={!repair} />
    {statusError ? <Notice title={t("Status could not be refreshed")} danger><p>{desktopMessage(t, statusError)}</p><p>{t("The displayed status is the last verified result.")}</p></Notice> : null}
    {agreement ? <>
      <div className="desktop-check">
        <input id="desktop-agreement-accept" aria-label={t("I accept this version of the installation agreement.")} type="checkbox" checked={agreementAccepted} disabled={busy} onChange={e => setAgreementAccepted(e.target.checked)} />
        <span><label htmlFor="desktop-agreement-accept">{t("I accept this version of the ")}</label><Dialog open={agreementOpen} onOpenChange={setAgreementOpen}>
          <DialogTrigger asChild><Button variant="link" className="desktop-agreement-link">{t("installation agreement")}</Button></DialogTrigger>
          <DialogContent className="desktop-agreement-dialog" showCloseButton={false}>
            <DialogTitle>{t("Installation agreement")}</DialogTitle>
            <DialogDescription>
              {preview ? t("StackHarbor · sample data") : agreement.publisher} · {t("Version {version}", { version: preview ? t("Preview") : agreement.version })}
              {pathTargets && <span className="block break-all">{t("Bash PATH file for this installation")} <code>{pathTargets.bash}</code></span>}
            </DialogDescription>
            <pre className="desktop-agreement" tabIndex={0} aria-label={t("Full installation agreement")}>{language === "zh-CN" ? agreement.text_zh_cn : agreement.text}</pre>
            <p className="caption">{t("Agreement hash:")} <code>{agreement.hash}</code></p>
            <DialogFooter><DialogClose asChild><Button variant="outline">{t("Close")}</Button></DialogClose></DialogFooter>
          </DialogContent>
        </Dialog>{language === "zh-CN" ? "。" : "."}</span>
      </div>
      <label className="desktop-check"><input type="checkbox" checked={cliAccepted} disabled={busy} onChange={e => setCliAccepted(e.target.checked)} /><span>{t("Install the required CLI at")} <code>{status.cli_path}</code>.</span></label>
      <label className="desktop-check"><input type="checkbox" checked={skillAccepted} disabled={busy} onChange={e => setSkillAccepted(e.target.checked)} /><span>{t("Install the required skill at")} <code>{status.skill_path}</code> {t("and supported Codex / Claude compatibility links.")}</span></label>
      <label className="desktop-check"><input type="checkbox" checked={configurePath} disabled={busy} onChange={e => setConfigurePath(e.target.checked)} />{t("Add the reversible managed PATH block shown in the agreement to the detected shell configuration. Bash keeps using its existing login profile.")}</label>
      {configurePath && (pathTargets
        ? <dl className="desktop-facts" aria-label={t("PATH files for this installation")}>
            <dt>{t("Bash PATH file")}</dt><dd><code>{pathTargets.bash}</code></dd>
            <dt>{t("Zsh PATH file")}</dt><dd><code>{pathTargets.zsh}</code></dd>
          </dl>
        : <Notice title={t("PATH files could not be previewed")} danger>
            {status.path_target_error ? <p>{desktopMessage(t, status.path_target_error)}</p> : null}
            <p>{t("Refresh the setup status or clear the PATH option to continue.")}</p>
          </Notice>)}
      <label className="desktop-check"><input type="checkbox" checked={autoStart} disabled={busy} onChange={e => setAutoStart(e.target.checked)} />{t("Start StackHarbor at login (optional). Projects are never started automatically.")}</label>
      {status.conflicts.length ? <label className="desktop-check"><input type="checkbox" checked={migrateConflicts} disabled={busy || checking} onChange={e => setApprovedConflicts(e.target.checked ? conflictKey : undefined)} />{t("Back up and migrate the conflicting entries listed above.")}</label> : null}
    </> : <Button variant="outline" disabled={busy} onClick={() => void loadAgreement()}>{t("Load full agreement")}</Button>}
    {error ? <Notice title={t("Setup needs attention")} danger><p>{desktopMessage(t, error)} {t("Check the actual status before trying setup again.")}</p></Notice> : null}
  </>;
  const actions = <div className="desktop-actions">
      <Button disabled={preview || busy || needsInspection || !agreement || !agreementAccepted || !cliAccepted || !skillAccepted || !pathPreviewReady || submitBlocked} onClick={() => void install()}>{t(busy ? "Verifying integrations…" : "Install and verify integrations")}</Button>
      <Button variant="outline" disabled={preview || busy || checking} onClick={onRefresh}>{t("Check actual status")}</Button>
      {onCancel ? <Button variant="ghost" disabled={busy} onClick={onCancel}>{t("Cancel repair")}</Button> : null}
  </div>;
  if (repair) return <DialogContent className="desktop-section desktop-repair-dialog" showCloseButton={false}
    onEscapeKeyDown={event => { if (busy) event.preventDefault(); }}
    onInteractOutside={event => event.preventDefault()}>
    <DialogTitle>{t("Repair desktop integrations")}</DialogTitle>
    <DialogDescription>{description}</DialogDescription>
    <div className="desktop-repair-body">{fields}</div>
    {actions}
  </DialogContent>;
  return <Panel className="desktop-section desktop-setup" aria-label={t("Desktop setup")}>
    <div><h1>{t("Set up StackHarbor")}</h1><p>{description}</p></div>
    {fields}
    {actions}
  </Panel>;
}

export function DesktopSettings() {
  const { t } = usePreferences();
  const context = useContext(DesktopContext);
  const [repair, setRepair] = useState(false);
  const [uninstall, setUninstall] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [needsInspection, setNeedsInspection] = useState(false);
  if (!context) return <section className="desktop-maintenance" aria-label={t("Desktop integrations")}>
    <h2>{t("Desktop integrations")}</h2>
    <Panel className="desktop-section">
      <p>{t("Open Settings in the StackHarbor macOS app to manage CLI and agent skill installation, shell PATH, background engine permissions, and login startup.")}</p>
    </Panel>
  </section>;
  const { status, update } = context;
  async function run(action: () => Promise<SetupStatus>, observation = false) {
    if (busy || (needsInspection && !observation)) return;
    setBusy(true); setError("");
    try { update(await action()); setUninstall(false); setNeedsInspection(false); }
    catch (e) { setNeedsInspection(true); setError(errorText(e)); }
    finally { setBusy(false); }
  }
  return <section className="desktop-maintenance" aria-label={t("Desktop integrations")}>
    <h2>{t("Desktop integrations")}</h2>
    <Panel className="desktop-section">
      <StatusDetails status={status} summary />
      {error && !uninstall ? <Notice title={t("Desktop action needs attention")} danger><p>{desktopMessage(t, error)} {t("Check the actual status before repeating this action.")}</p></Notice> : null}
      <div className="desktop-actions">
        <Dialog open={repair} onOpenChange={open => {
          setRepair(open);
          if (open) void run(desktop.status, true);
        }}>
          <DialogTrigger asChild><Button variant="outline" disabled={busy || needsInspection}>{t("Repair integrations")}</Button></DialogTrigger>
          {repair && <SetupPanel status={status} statusError={error} checking={busy} onComplete={next => { update(next); if (ready(next)) setRepair(false); }}
            onRefresh={() => void run(desktop.status, true)} onCancel={() => setRepair(false)} />}
        </Dialog>
        <Button variant="outline" disabled={busy || needsInspection} onClick={() => void run(() => desktop.autostart(!status.autostart.enabled))}>{t(status.autostart.enabled ? "Disable login startup" : "Enable login startup")}</Button>
        <Button variant="outline" disabled={busy} onClick={() => void run(desktop.status, true)}>{t("Check actual status")}</Button>
        <Button variant="outline" disabled={busy || needsInspection} onClick={() => setUninstall(true)}>{t("Uninstall integrations…")}</Button>
      </div>
    </Panel>
    {uninstall ? <Dialog open onOpenChange={open => { if (!open && !busy) setUninstall(false); }}><DialogContent showCloseButton={!busy}>
      <DialogTitle>{t("Remove StackHarbor integrations?")}</DialogTitle>
      <DialogDescription>{t("Stop your projects explicitly before uninstalling. This action removes only owned, unmodified CLI, skill and shell integrations. Your workspace YAML and user history are preserved.")}</DialogDescription>
      <p>{t("Uninstalling does not stop projects. The engine refuses removal while projects are running.")}</p>
      {error ? <Notice title={t("Desktop action needs attention")} danger><p>{desktopMessage(t, error)} {t("Check the actual status before repeating this action.")}</p><Button variant="outline" disabled={busy} onClick={() => void run(desktop.status, true)}>{t("Check actual status")}</Button></Notice> : null}
      <DialogFooter><Button disabled={busy || needsInspection} variant="destructive" onClick={() => void run(desktop.uninstall)}>{t("Remove owned integrations")}</Button><Button variant="outline" disabled={busy} onClick={() => setUninstall(false)}>{t("Cancel")}</Button></DialogFooter>
    </DialogContent></Dialog> : null}
  </section>;
}

const previewAgreement: DesktopAgreement = {
  version: "preview", hash: "preview-only-not-an-installation-agreement", publisher: "StackHarbor · sample data",
  text_zh_cn: "仅供预览\n\n真实桌面应用在执行任何外部写入前，会从已安装的应用包加载完整的版本化安装协议。\n\n必需命令行程序：~/.local/bin/stackharbor\n必需完整技能：~/.agents/skills/stackharbor\n安装前会列出兼容链接。\n\n可选 shell 配置预览：\n# >>> StackHarbor managed PATH >>>\nexport PATH=\"$HOME/.local/bin:$PATH\"\n# <<< StackHarbor managed PATH <<<\n\n真实协议包含检测到的 shell 路径、文件归属与备份规则、发布者和声明。",
  text: "PREVIEW ONLY\n\nThe real desktop app loads the complete versioned agreement from its installed bundle before any external writes.\n\nRequired CLI: ~/.local/bin/stackharbor\nRequired canonical skill: ~/.agents/skills/stackharbor\nCompatibility links are disclosed before installation.\n\nOptional shell configuration preview:\n# >>> StackHarbor managed PATH >>>\nexport PATH=\"$HOME/.local/bin:$PATH\"\n# <<< StackHarbor managed PATH <<<\n\nThe real agreement includes detected shell paths, ownership and backup rules, publisher and notices.",
};
export function SetupPreview() {
  const route = useLocation();
  const { t } = usePreferences();
  const requested = new URLSearchParams(route.search).get("state") ?? "new";
  const state = ["new", "conflict", "approval", "disabled", "complete"].includes(requested) ? requested : "new";
  const previewStates = { new: "New installation", conflict: "Existing files", approval: "Approval pending", disabled: "Background disabled", complete: "Setup complete" };
  const status: SetupStatus = {
    complete: state === "complete", version: "preview", bundle_id: "com.xahacktech.stackharbor", installed_path: "/Applications/StackHarbor.app",
    cli_path: "~/.local/bin/stackharbor", skill_path: "~/.agents/skills/stackharbor", path_blocks_written: state === "complete",
    path_targets: { bash: "~/.profile", zsh: "~/.zprofile" }, path_target_error: null,
    agreement: { version: "preview", hash: previewAgreement.hash, accepted: state === "complete" },
    autostart: { enabled: false, status: "off" }, background: { status: state === "approval" ? "requiresApproval" : state === "disabled" ? "disabled" : "enabled" },
    conflicts: state === "conflict" ? [{ path: "~/.local/bin/stackharbor", reason: "An existing unmanaged file would be preserved." }] : [], issues: [],
  };
  return <main className="desktop-setup-page"><p>{t("Settings")} · {t("Browser preview")}</p><nav className="desktop-actions" aria-label={t("Preview states")}>{Object.entries(previewStates).map(([value, label]) => <a href={`?state=${value}`} key={value}>{t(label)}</a>)}</nav><SetupPanel key={state} status={status} preview onComplete={() => {}} onRefresh={() => {}} /></main>;
}
