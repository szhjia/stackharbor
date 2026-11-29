import { usePreferences } from "../lib/preferences";
import { useMemo } from "react";
import type { Session } from "../api/types";
import { sessionStale } from "../api/types";
import type { ListColumn } from "../components/DataList";
import { DataList } from "../components/DataList";
import { Status } from "../components/Status";
import { WorkspaceInfo } from "../components/WorkspaceInfo";
import { WorkspaceLink } from "../components/WorkspaceLink";
const sessionInfoCell: ListColumn<Session>["cell"] = ({row}) => <WorkspaceInfo session={row.original} />;
const connectionState = (s: Session, now: number) =>
  !s.available ? "unavailable" : sessionStale(s, now) ? "stale" : s.identity.protocol_version !== 1 ? "unsupported" : "Live";
export function Workspaces({
  sessions,
  now,
  fill,
}: {
  sessions: Session[];
  now: number;
  fill?: boolean;
}) {
  const {t: tr} = usePreferences();
  const columns = useMemo<ListColumn<Session>[]>(
    () => [
      {
        accessorFn: (s) => s.root,
        id: "root",
        header: tr("Workspace"),
        cell: ({ row }) => <WorkspaceLink sessionID={row.original.identity.session_id} root={row.original.root} />,
      },
      {
        id: "state",
        header: tr("Status"),
        accessorFn: (s) => connectionState(s, now),
        cell: ({ row }) => (
          <span title={row.original.error?.message}>
            <Status value={connectionState(row.original, now)} />
          </span>
        ),
      },
      {
        accessorFn: (s) => s.identity.session_id,
        id: "session",
        header: tr("Session"),
        cell: sessionInfoCell,
      },
    ],
    [now, tr],
  );
  return (
    <DataList
      data={sessions}
      columns={columns}
      label="workspaces"
      fill={fill}
      searchText={s => [s.root, s.identity.session_id, s.terminal || tr("Foreground session"), s.tty, s.pid, connectionState(s, now), tr(connectionState(s, now))].join(" ")}
      empty={tr("No foreground sessions")}
    />
  );
}
