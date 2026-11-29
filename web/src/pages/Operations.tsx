import { usePreferences } from "../lib/preferences";
import { Link, useSearchParams } from "react-router";
import { operationPath, workspacePath } from "../routes";
import { useQueries, useQueryClient } from "@tanstack/react-query";
import { api, actionableError } from "../api/client";
import type { Session, Operation } from "../api/types";
import { terminalStates } from "../api/types";
import { DataList } from "../components/DataList";
import { DefinitionList } from "../components/DefinitionList";
import { Status } from "../components/Status";
import { Button } from "../components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "../components/ui/dialog";
import { Notice } from "../components/Notice";
import type { ListColumn } from "../components/DataList";
import { exactOperationQuery } from "../lib/operation-query";
import type { TrackedOperation } from "../lib/operation-tracking";
import { ChevronRight } from "lucide-react";

// TanStack mounts the cell renderer as a component. Keep it stable across refreshes.
const OperationDetails: NonNullable<ListColumn<Operation>["cell"]> = ({ row }) => {
  const {t: tr} = usePreferences();
  const {id, session_id: sessionID, action, results, error} = row.original;
  const count = results.length;
  const label = count ? tr(count === 1 ? "1 target" : "{count} targets", {count}) : tr("Details");

  return <Dialog>
    <DialogTrigger asChild>
      <Button type="button" variant="outline" size="sm">
        {label}<ChevronRight data-icon="inline-end" aria-hidden="true" />
      </Button>
    </DialogTrigger>
    <DialogContent className="max-h-(--dialog-max-height) overflow-y-auto sm:max-w-(--dialog-max-width)">
      <DialogHeader className="pr-8">
        <DialogTitle>{tr("Operation details")}</DialogTitle>
        <DialogDescription className="wrap-anywhere">{tr(action)}</DialogDescription>
      </DialogHeader>
      <DefinitionList items={[{
        label: tr("Operation ID"),
        mono: true,
        value: <DialogClose asChild><Link className="underline underline-offset-2" to={operationPath(sessionID, id)}>{id}</Link></DialogClose>,
      }]} />
      {error ? <p className="wrap-anywhere text-destructive">{error.message}</p> : null}
      <section className="grid gap-2">
        <h3 className="text-sm font-semibold">{tr("Per-target outcomes")}</h3>
        {count ? <ul className="divide-y divide-border">
          {results.map(result => <li key={result.target} className="grid gap-1.5 py-2 first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-center gap-2">
              <span className="mono min-w-0 flex-1">{result.target}</span>
              <Status value={result.state} />
              <DialogClose asChild>
                <Link className="underline underline-offset-2" aria-label={tr("Logs for {name}", {name: result.target})}
                  to={workspacePath(sessionID, "logs", result.target)}>{tr("Logs")}</Link>
              </DialogClose>
            </div>
            {result.error ? <p className="caption wrap-anywhere">{result.error.message}</p> : null}
          </li>)}
        </ul> : <p className="caption">{tr("No target outcomes yet")}</p>}
      </section>
    </DialogContent>
  </Dialog>;
};

export function Operations({
  sessions,
  tracked,
  connected,
  onError,
}: {
  sessions: Session[];
  tracked: TrackedOperation[];
  connected: boolean;
  onError: (s: string) => void;
}) {
  const {t: tr, language} = usePreferences();
  const cache = useQueryClient();
  const roots = new Map(sessions.map(s => [s.identity.session_id, s.root]));
  const [params] = useSearchParams();
  const sessionID = params.get("session");
  const operationID = params.get("operation");
  const requested = new Map(tracked.map(operation => [`${operation.session_id}/${operation.id}`, operation]));
  if (sessionID && operationID) requested.set(`${sessionID}/${operationID}`, {session_id: sessionID, id: operationID});
  const lists = useQueries({
    queries: sessions.map((s) => ({
      queryKey: ["operations", s.identity.session_id],
      queryFn: () => api.operations(s.identity.session_id),
      retry: false,
      refetchInterval: connected ? false : 5000,
    })),
  });
  const exact = useQueries({
    queries: [...requested.values()].map(operation => exactOperationQuery(operation, sessions, connected)),
  });
  const rows = new Map<string, Operation>();
  for (const query of [...lists, ...exact]) {
    if (query.data) {
      for (const op of Array.isArray(query.data) ? query.data : [query.data])
        rows.set(op.session_id + "/" + op.id, op);
    }
  }
  const columns: ListColumn<Operation>[] = [
    {
      id: "number",
      header: tr("No."),
      cell: ({ row }) => <span className="caption">{row.index + 1}</span>,
    },
    {
      accessorKey: "id",
      header: tr("Operation"),
      cell: ({ row }) => <strong className="wrap-anywhere">{tr(row.original.action)}</strong>,
    },
    {
      accessorKey: "session_id",
      header: tr("Session"),
      cell: ({ row }) => {
        const id = row.original.session_id;
        return roots.get(id) ? <span className="mono caption">{id}</span>
          : <Link className="mono caption" to={workspacePath(id)}>{id}</Link>;
      },
    },
    {
      id: "path",
      header: tr("Workspace path"),
      cell: ({ row }) => {
        const id = row.original.session_id;
        const root = roots.get(id);
        return root ? <Link className="wrap-anywhere" to={workspacePath(id)}>{root}</Link>
          : <span className="caption">{tr("Unknown")}</span>;
      },
    },
    {
      accessorKey: "created_at",
      header: tr("Created"),
      cell: ({ row }) => <time className="caption" dateTime={row.original.created_at}>{new Date(row.original.created_at).toLocaleString(language)}</time>,
    },
    {
      accessorKey: "updated_at",
      header: tr("Updated"),
      cell: ({ row }) => row.original.updated_at
        ? <time className="caption" dateTime={row.original.updated_at}>{new Date(row.original.updated_at).toLocaleString(language)}</time>
        : <span className="caption">—</span>,
    },
    {
      accessorKey: "state",
      header: tr("Result"),
      cell: ({ row }) => <Status value={row.original.state} />,
    },
    {
      id: "results",
      header: tr("Per-target outcomes"),
      cell: OperationDetails,
    },
    {
      id: "cancel",
      header: tr("Control"),
      cell: ({ row }) =>
        !terminalStates.has(row.original.state) ? (
          <Button
            variant="outline"
            onClick={() =>
              void api
                .cancel(row.original.session_id, row.original.id)
                .catch((e) => onError(actionableError(e)))
            }
          >{tr("Cancel operation")}{" "}</Button>
        ) : null,
    },
  ];
  return (
    <>
      {[...lists, ...exact].some((q) => q.error) ? (
        <Notice title={tr("Some operation outcomes are unavailable")}>
          <p>{tr("Reconnect to the exact session. Missing results do not imply success.")}</p>
          <Button variant="outline" onClick={() => void cache.invalidateQueries({
            predicate: query => ["operation", "operations"].includes(String(query.queryKey[0])) && query.state.status === "error",
          })}>{tr("Retry unavailable outcomes")}</Button>
        </Notice>
      ) : null}
      <DataList
        data={[...rows.values()].sort((a, b) =>
          b.created_at.localeCompare(a.created_at),
        )}
        columns={columns}
        searchText={op => [op.id, op.session_id, roots.get(op.session_id), op.action, tr(op.action), op.state, tr(op.state), op.error?.message, ...op.results.flatMap(r => [r.target, r.state, tr(r.state), r.error?.message])].join(" ")}
        label="operations"
        fill
        loading={lists.some(query => query.isLoading) || exact.some(query => query.isLoading)}
        empty={tr("No recorded operations")}
        emptyDescription={tr("Reviewed actions appear here with their per-target results.")}
      />
    </>
  );
}
