import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, actionableError } from "../api/client";
import { logKey, mergeLogPage } from "../api/logs";
import type { LogState } from "../api/types";
import { usePreferences } from "../lib/preferences";
import { LogView } from "./LogView";
import { Notice } from "./Notice";

export function SessionLogs({session, target, connected}: {session: string; target: string; connected: boolean}) {
  const {t: tr} = usePreferences();
  const cache = useQueryClient();
  const key = logKey(session, target);
  const logs = useQuery({
    queryKey: key,
    queryFn: async (): Promise<LogState> => {
      const before = cache.getQueryData<LogState>(key);
      const page = await api.logs(session, target, before?.cursor ?? "");
      const latest = cache.getQueryData<LogState>(key);
      return {
        entries: mergeLogPage(latest?.entries ?? [], page),
        cursor: latest && !page.reset && (latest.entries.at(-1)?.sequence ?? 0) > page.next_cursor
          ? latest.cursor : page.cursor,
        gap: page.gap ? page.dropped : (latest?.gap ?? 0),
      };
    },
    retry: false,
    staleTime: Infinity,
  });
  if (logs.isPending) return <p role="status">{tr("Loading logs…")}</p>;
  const state = logs.data;
  const unavailable = logs.error ? tr(actionableError(logs.error)) : state?.unavailable;
  if (unavailable && !state?.entries.length)
    return <Notice title={tr("Logs unavailable")}>{unavailable}</Notice>;
  return state ? <LogView
    key={key.join(":")}
    entries={state.entries}
    gap={state.gap}
    connected={connected}
    unavailable={unavailable}
  /> : null;
}
