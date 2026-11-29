import { createContext, useContext, useMemo, useState } from "react";
import { Link } from "react-router";
import { MoreHorizontal } from "lucide-react";
import { controllable, type Node, type Session } from "../api/types";
import { DataList, type ListColumn } from "../components/DataList";
import { MetricValue } from "../components/MetricView";
import { NodeInfo } from "../components/NodeInfo";
import { Notice } from "../components/Notice";
import { Panel } from "../components/Panel";
import { SessionLogs } from "../components/SessionLogs";
import { WorkspaceInfo } from "../components/WorkspaceInfo";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Field, FieldLabel } from "../components/ui/field";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { matchesSearch, nodeSearchText, useListQuery } from "../lib/list-state";
import { usePreferences } from "../lib/preferences";
import { applicationPath, workspacePath } from "../routes";

export interface ActionRequest {
  session: Session;
  action: string;
  targets: string[];
  port?: number;
}

const NodeControls = createContext({session: "", usable: false, plan: (_action: string, _ids: string[]) => {}});

function NodeActions({node}: {node: Node}) {
  const {t: tr} = usePreferences();
  const {session, usable, plan} = useContext(NodeControls);
  const actions = node.allowed_actions.filter(action => action !== "release");
  const focusKey = `${session}/${node.id}/actions`;
  return <div className="action-list node-actions">
    <Button size="sm" variant="ghost" asChild><Link aria-label={tr("Logs for {name}", {name: node.id})} to={workspacePath(session, "logs", node.id)}>{tr("Logs")}</Link></Button>
    {actions.length ? <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button size="icon-sm" variant="ghost" aria-label={tr("Actions for {name}", {name: node.id})} disabled={!usable} data-focus-key={focusKey}><MoreHorizontal /></Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end"><DropdownMenuGroup>
        {actions.map(action => <DropdownMenuItem key={action} data-focus-key={focusKey} disabled={!usable}
          onSelect={() => plan(action, [node.id])}>{tr(action[0].toUpperCase() + action.slice(1))}</DropdownMenuItem>)}
      </DropdownMenuGroup></DropdownMenuContent>
    </DropdownMenu> : null}
  </div>;
}

const nodeIdentity: ListColumn<Node>["cell"] = ({row}) => <NodeInfo node={row.original} kind="identity" />;
const nodeState: ListColumn<Node>["cell"] = ({row}) => <NodeInfo node={row.original} kind="state" />;
const nodePorts: ListColumn<Node>["cell"] = ({row}) => <NodeInfo node={row.original} kind="ports" />;
const nodeActions: ListColumn<Node>["cell"] = ({row}) => <NodeActions node={row.original} />;

function SessionNodes({nodes, kind}: {nodes: Node[]; kind: "task" | "resource"}) {
  const {t: tr} = usePreferences();
  const {session, usable, plan} = useContext(NodeControls);
  const {search} = useListQuery();
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const selectedNodes = nodes.filter(node => selected.has(node.id));
  const hiddenSelected = selectedNodes.filter(node => !matchesSearch(nodeSearchText(node, tr), search)).length;
  const actions = ["start", "stop", "restart"].filter(action =>
    selectedNodes.length > 0 && selectedNodes.every(node => node.allowed_actions.includes(action)));
  const columns = useMemo<ListColumn<Node>[]>(() => [
    {id: "select", header: tr("Select"), cell: ({row}) => {
      const node = row.original;
      return <label className="node-selection" htmlFor={`select-${session}-${node.id}`}><Checkbox
        id={`select-${session}-${node.id}`} aria-label={tr("Select {name}", {name: node.id})}
        checked={selected.has(node.id)} disabled={!usable || !node.allowed_actions.length}
        onCheckedChange={checked => setSelected(previous => {
          const next = new Set(previous);
          if (checked) next.add(node.id); else next.delete(node.id);
          return next;
        })}
      /></label>;
    }},
    {accessorKey: "id", header: tr(kind === "task" ? "Task" : "Resource"), cell: nodeIdentity},
    {accessorKey: "state", header: tr("State"), cell: nodeState},
    ...(kind === "resource" ? [
      {id: "ports", header: tr("Ports"), cell: nodePorts},
      {id: "cpu", header: "CPU", cell: ({row}) => <MetricValue metric={row.original.metric} kind="cpu" />},
      {id: "memory", header: tr("Memory"), cell: ({row}) => <MetricValue metric={row.original.metric} kind="memory" />},
    ] satisfies ListColumn<Node>[] : []),
    {id: "actions", header: tr("Actions"), cell: nodeActions},
  ], [kind, selected, session, tr, usable]);
  return <>
    {selectedNodes.length ? <div className="toolbar node-toolbar">
      <span>{tr("{count} nodes selected", {count: selectedNodes.length})}</span>
      {hiddenSelected ? <span className="caption">{tr("{count} selected outside this filter", {count: hiddenSelected})}</span> : null}
      <div className="action-list">
        <Button variant="ghost" onClick={() => setSelected(new Set())}>{tr("Clear selection")}</Button>
        {actions.map(action => <Button key={action} variant="outline" disabled={!usable}
          onClick={() => plan(action, selectedNodes.map(node => node.id))}>{tr("{action} selected", {action: tr(action)})}</Button>)}
      </div>
    </div> : null}
    <DataList data={nodes} columns={columns} searchText={node => nodeSearchText(node, tr)}
      label={kind === "task" ? "tasks" : "dependency resources"} layout={kind === "task" ? "tasks" : "nodes"}
      empty={tr(kind === "task" ? "No tasks in this workspace" : "No dependency resources in this workspace")}
      emptyDescription={tr("Nodes declared by this workspace appear here.")} />
  </>;
}

export function WorkspaceDetail({
  session, now, connected, inventoryUnavailable = false, onPlan, tab, target, onTabChange, onTargetChange,
}: {
  session: Session;
  now: number;
  connected: boolean;
  inventoryUnavailable?: boolean;
  onPlan: (requests: ActionRequest[]) => void;
  tab: string;
  target: string;
  onTabChange: (tab: string) => void;
  onTargetChange: (target: string) => void;
}) {
  const {t: tr} = usePreferences();
  const sessionID = session.identity.session_id;
  const usable = !inventoryUnavailable && controllable(session, now);
  const nodes = session.snapshot?.nodes ?? [];
  const tasks = nodes.filter(node => node.kind === "task");
  const dependencies = nodes.filter(node => node.kind === "resource");
  const plan = (action: string, targets: string[]) => onPlan([{session, action, targets}]);
  return <NodeControls.Provider value={{session: sessionID, usable, plan}}>
    <section className="detail workspace-detail">
      <Panel>
        <div className="workspace-summary-top">
          <p className="workspace-path mono">{session.root}</p>
          <div className="workspace-summary-actions">
            <WorkspaceInfo session={session} />
            <Button size="sm" variant="outline" disabled={!usable} onClick={() => plan("close", [])}>{tr("Close session")}</Button>
          </div>
        </div>
      </Panel>
      {!usable ? <Notice title={tr(session.identity.protocol_version !== 1 ? "Unsupported protocol" : "State is unavailable or stale")}>
        {tr("Actions require a fresh snapshot from this exact session.")}
      </Notice> : null}
      {session.snapshot?.diagnostics.map((diagnostic, index) => <Notice key={index} title={diagnostic.code} danger={diagnostic.severity === "error"}>
        {diagnostic.message}
      </Notice>)}
      <Tabs value={tab} onValueChange={onTabChange}>
        <TabsList className="detail-tabs">
          <TabsTrigger value="session">{tr("Session")}</TabsTrigger>
          {tasks.length || tab === "tasks" ? <TabsTrigger value="tasks">{tr("Tasks")}</TabsTrigger> : null}
          {dependencies.length || tab === "dependencies" ? <TabsTrigger value="dependencies">{tr("Dependencies")}</TabsTrigger> : null}
          <TabsTrigger value="logs">{tr("Logs")}</TabsTrigger>
        </TabsList>
        <TabsContent value="session">
          <div className="action-list">
            <Button asChild><Link to={applicationPath({scope: sessionID})}>{tr("View applications")}</Link></Button>
            {nodes.some(node => node.kind === "service" && node.ownership === "session") ? <Button variant="outline" asChild>
              <Link to={applicationPath({scope: sessionID, bulk: "1"})}>{tr("Batch operations")}</Link>
            </Button> : null}
            <Button variant="outline" asChild>
              <Link to={`/resources?${new URLSearchParams({session: sessionID})}`}>{tr("Runtime diagnostics")}</Link>
            </Button>
          </div>
        </TabsContent>
        <TabsContent value="tasks"><SessionNodes nodes={tasks} kind="task" /></TabsContent>
        <TabsContent value="dependencies"><SessionNodes nodes={dependencies} kind="resource" /></TabsContent>
        <TabsContent value="logs">
          <Field className="filter-field">
            <FieldLabel htmlFor="log-target">{tr("Log target")}</FieldLabel>
            <Select value={target ? `node:${target}` : "all"} onValueChange={value => onTargetChange(value === "all" ? "" : value.slice(5))}>
              <SelectTrigger id="log-target" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent position="popper"><SelectGroup>
                <SelectItem value="all">{tr("All nodes")}</SelectItem>
                {target && !nodes.some(node => node.id === target) ? <SelectItem value={`node:${target}`}>{target}{" "}{tr("(not currently observed)")}</SelectItem> : null}
                {nodes.map(node => <SelectItem key={node.id} value={`node:${node.id}`}>{node.id}</SelectItem>)}
              </SelectGroup></SelectContent>
            </Select>
          </Field>
          <SessionLogs key={JSON.stringify([sessionID, target])} session={sessionID} target={target} connected={connected && session.available} />
        </TabsContent>
      </Tabs>
    </section>
  </NodeControls.Provider>;
}
