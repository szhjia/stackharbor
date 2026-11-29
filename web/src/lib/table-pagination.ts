import { useEffect } from "react";
import { useLocation, useSearchParams } from "react-router";

export const pageSizes = [10, 20, 50] as const;
const defaultPageSize = 20;

export type TablePagination = {
  page: number;
  size: number;
  total: number;
  pageCount: number;
  setPage: (page: number) => void;
  setSize: (size: number) => void;
};

function writePage(params: URLSearchParams, page: number) {
  if (page === 1) params.delete("page");
  else params.set("page", String(page));
}

export function useTablePagination(total: number, ready = true) {
  const [params, setParams] = useSearchParams();
  const {state: historyState} = useLocation();
  const requestedSize = Number(params.get("size"));
  const size = pageSizes.find(value => value === requestedSize) ?? defaultPageSize;
  const rawPage = Number(params.get("page"));
  const requestedPage = Number.isSafeInteger(rawPage) && rawPage > 0 ? rawPage : 1;
  const pageCount = Math.max(1, Math.ceil(total / size));
  const page = Math.min(requestedPage, pageCount);

  // Wait for the first complete list before clamping a deep link.
  useEffect(() => {
    if (!ready || requestedPage === page) return;
    const next = new URLSearchParams(params);
    writePage(next, page);
    setParams(next, {replace: true, state: historyState});
  }, [ready, requestedPage, page, params, setParams, historyState]);

  const pagination: TablePagination = {
    page, size, total, pageCount,
    setPage(value) {
      const next = new URLSearchParams(params);
      writePage(next, value);
      setParams(next);
    },
    setSize(value) {
      const next = new URLSearchParams(params);
      if (value === defaultPageSize) next.delete("size");
      else next.set("size", String(value));
      writePage(next, 1);
      setParams(next);
    },
  };
  return {pagination, offset: (page - 1) * size};
}
