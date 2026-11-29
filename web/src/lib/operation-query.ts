import { queryOptions, type Query } from "@tanstack/react-query";
import { api, ApiFailure } from "../api/client";
import { terminalStates, type Operation, type Session } from "../api/types";
import type { TrackedOperation } from "./operation-tracking";

export function operationKey(session: string, id: string) {
  return ["operation", session, id] as const;
}

export function exactOperationQuery(operation: TrackedOperation, sessions: Session[], connected: boolean) {
  const {session_id: session, id} = operation;
  return queryOptions({
    queryKey: operationKey(session, id),
    queryFn: () => api.operation(session, id),
    retry: false,
    refetchInterval: (query: Query<Operation>) => {
      if (terminalStates.has(query.state.data?.state ?? "")) return false;
      if (!query.state.error) return connected ? false : 5000;
      if (!sessions.some(current => current.identity.session_id === session && current.available)
        || (query.state.error instanceof ApiFailure && [404, 410].includes(query.state.error.status))) return false;
      return Math.min(30000, 1000 * 2 ** Math.min(query.state.errorUpdateCount, 5));
    },
  });
}
