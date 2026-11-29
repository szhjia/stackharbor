import { queryOptions } from "@tanstack/react-query";
import { api } from "../api/client";

export const workspaceCatalogueQuery = queryOptions({
  queryKey: ["workspaces"],
  queryFn: () => api.workspaces(),
  retry: false,
  staleTime: 10000,
  refetchInterval: query => query.state.data?.workspaces.some(item => item.recovery?.state === "checking") ? 1000 : false,
});
