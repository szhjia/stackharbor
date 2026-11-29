import { useLayoutEffect, useRef, type ComponentProps, type ReactNode } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { usePreferences } from "../lib/preferences";
import { pageSizes, type TablePagination } from "../lib/table-pagination";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { Table } from "./ui/table";

function AdminTableToolbar({action, filters}: {action?: ReactNode; filters?: ReactNode}) {
  if (!action && !filters) return null;
  return <div className="admin-table-toolbar">{action}{filters}</div>;
}

function AdminPagination({label, pagination}: {label: string; pagination: TablePagination}) {
  const {t: tr} = usePreferences();
  const {page, size, total, pageCount, setPage, setSize} = pagination;
  return <nav className="admin-table-pagination" aria-label={tr("{label} pagination", {label})}>
    <span aria-live="polite">{tr("Total {count} records", {count: total})}</span>
    <div className="admin-table-page-controls">
      <label>{tr("Per page")}
        <select value={size} onChange={event => setSize(Number(event.target.value))}>
          {pageSizes.map(value => <option key={value} value={value}>{value}</option>)}
        </select>
      </label>
      {pageCount > 1 ? <select aria-label={tr("Select page")} value={page}
        onChange={event => setPage(Number(event.target.value))}>
        {Array.from({length: pageCount}, (_, index) => index + 1).map(value =>
          <option key={value} value={value}>{tr("Page {page}", {page: value})}</option>)}
      </select> : null}
      <span aria-live="polite">{tr("Page {page} of {total}", {page, total: pageCount})}</span>
      <div className="admin-table-page-arrows">
        <Button type="button" variant="outline" size="icon-xs" aria-label={tr("Previous page")}
          disabled={page === 1} onClick={() => setPage(page - 1)}><ChevronLeft aria-hidden /></Button>
        <Button type="button" variant="outline" size="icon-xs" aria-label={tr("Next page")}
          disabled={page === pageCount} onClick={() => setPage(page + 1)}><ChevronRight aria-hidden /></Button>
      </div>
    </div>
  </nav>;
}

type AdminTableProps = Omit<ComponentProps<typeof Table>, "aria-label" | "className"> & {
  label: string;
  action?: ReactNode;
  filters?: ReactNode;
  pagination: TablePagination;
  className?: string;
  layout?: string;
  fill?: boolean;
  empty?: ReactNode;
};

// Adapted from phrase-atlas 56150af, apps/admin/src/admin-table.tsx.
export function AdminTable({label, action, filters, pagination, className, layout, fill = false, empty, ...props}: AdminTableProps) {
  const {t: tr} = usePreferences();
  const frame = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const {page, size} = pagination;

  useLayoutEffect(() => {
    const element = frame.current;
    if (!fill || !element) return;

    // Document position stays stable while the outer page scrolls.
    const updateTop = () => {
      const top = Math.ceil(element.getBoundingClientRect().top + window.scrollY);
      element.style.setProperty("--admin-table-top", `${top}px`);
    };

    updateTop();
    window.addEventListener("resize", updateTop);
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(updateTop);
    const toolbar = element.querySelector(".admin-table-toolbar");
    const header = element.closest("main")?.querySelector("header.app-header");
    if (toolbar) observer?.observe(toolbar);
    if (header) observer?.observe(header);
    for (let parent = element.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
      observer?.observe(parent);
    }
    return () => {
      window.removeEventListener("resize", updateTop);
      observer?.disconnect();
    };
  }, [fill]);

  useLayoutEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 0;
  }, [page, size]);

  return <div ref={frame} className={cn("admin-table", className)} data-layout={layout} data-fill={fill || undefined}>
    <AdminTableToolbar action={action} filters={filters} />
    <div className="admin-table-frame">
      <div ref={scroller} className="admin-table-scroll" role="region" aria-label={tr("{label} table scroll area", {label})}
        tabIndex={0}>
        {props.children ? <Table aria-label={label} {...props} /> : null}
        {empty}
      </div>
      <AdminPagination label={label} pagination={pagination} />
    </div>
  </div>;
}
