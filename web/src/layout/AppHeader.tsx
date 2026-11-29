import { Fragment } from "react";
import { usePreferences } from "../lib/preferences";
import { Link } from "react-router";
import { PanelLeftClose, PanelLeftOpen, RefreshCw } from "lucide-react";
import { workspacePath } from "../routes";
import { Status } from "../components/Status";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "../components/ui/breadcrumb";
import { Button } from "../components/ui/button";

type BreadcrumbDestination = {to: string; state?: {logSession: string; logTarget: string}};

export function AppHeader({sidebarCollapsed, onToggleSidebar, page, sessionID, workspace, tab, applicationList, applicationName, status, refreshing, onRefresh}: {
  sidebarCollapsed: boolean;
  onToggleSidebar: () => void;
  page: string;
  sessionID?: string;
  workspace?: string;
  tab: string;
  applicationList?: BreadcrumbDestination;
  applicationName?: string;
  status: string;
  refreshing: boolean;
  onRefresh: () => void;
}) {
  const {t: tr} = usePreferences();
  const workspaceLabel = workspace || tr("Workspace detail");
  const crumbs: ({label: string} & Partial<BreadcrumbDestination>)[] = applicationList ? [
    {label: tr("Applications"), ...applicationList},
    {label: applicationName ? `${applicationName} · ${tr("Logs")}` : tr("Logs")},
  ] : sessionID ? [
    {label: tr("Workspaces"), to: "/workspaces"},
    ...(tab === "session" ? [{label: workspaceLabel}] : [
      {label: workspaceLabel, to: workspacePath(sessionID)},
      {label: tr(tab[0].toUpperCase() + tab.slice(1))},
    ]),
  ] : [{label: tr(page)}];
  return (
    <header className="app-header">
      <div className="app-header-start">
        <Button variant="ghost" size="icon-sm" className="sidebar-toggle"
          aria-label={sidebarCollapsed ? tr("Expand sidebar") : tr("Collapse sidebar")}
          title={sidebarCollapsed ? tr("Expand sidebar") : tr("Collapse sidebar")}
          aria-controls="app-sidebar" aria-expanded={!sidebarCollapsed}
          onClick={onToggleSidebar}>
          {sidebarCollapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
        </Button>
        <Breadcrumb aria-label={tr("Breadcrumb")} className="app-breadcrumb">
          <BreadcrumbList>
            {crumbs.map(({label, to, state}, index) => <Fragment key={to ?? "current"}>
              {index > 0 ? <BreadcrumbSeparator /> : null}
              <BreadcrumbItem className="min-w-0 wrap-anywhere">
                {to ? <BreadcrumbLink asChild><Link to={to} state={state} title={label}>{label}</Link></BreadcrumbLink>
                  : <h1><BreadcrumbPage title={label}>{label}</BreadcrumbPage></h1>}
              </BreadcrumbItem>
            </Fragment>)}
          </BreadcrumbList>
        </Breadcrumb>
      </div>
      <div className="connection">
        <Status value={status} />
        <Button variant="outline" disabled={refreshing} onClick={onRefresh}>
          <RefreshCw data-icon="inline-start" className={refreshing ? "animate-spin" : undefined} />{tr("Refresh")}{" "}</Button>
      </div>
    </header>
  );
}
