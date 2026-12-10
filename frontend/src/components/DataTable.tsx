// 全平台数据表格唯一实现：TanStack Table（排序 / 过滤 / 分页 / 列显隐）+ shadcn Table 原语。
// 服务端分页走 manual（审计页）；行展开（设备详情）走 expandedContent 回调；列显隐/排序全默认开启。
import { Fragment, useRef, useState, type ReactNode } from 'react';
import {
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
  type ColumnDef,
  type SortingState,
  type VisibilityState,
} from '@tanstack/react-table';
import {
  ArrowDown,
  ArrowUp,
  ChevronLeft,
  ChevronRight,
  ChevronsUpDown,
  Search,
  SlidersHorizontal,
} from 'lucide-react';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { Alert, AlertDescription } from '@/components/ui/alert';
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { cn } from '@/lib/utils';
import { useI18n } from '@/i18n';

export interface ManualPagination {
  pageIndex: number;
  pageCount: number;
  total: number;
  onPageChange: (page: number) => void;
}

interface DataTableProps<TData> {
  columns: ColumnDef<TData, any>[];
  data: TData[];
  loading?: boolean;
  error?: string | null;
  emptyMessage?: ReactNode;
  /** 启用全局搜索框（客户端过滤） */
  searchPlaceholder?: string;
  /** 搜索框/分页左侧的自定义过滤控件（下拉等） */
  filters?: ReactNode;
  /** 分页右侧的动作区（按钮等）；列显隐开关自动置于其右 */
  actions?: ReactNode;
  initialSorting?: SortingState;
  pageSize?: number;
  manual?: ManualPagination;
  /** 行展开：返回展开区内容；展开态由页面持有（懒加载详情），页面内控件负责切换 */
  expandedContent?: (row: TData) => ReactNode;
  isExpanded?: (row: TData) => boolean;
  onRowClick?: (row: TData) => void;
  isRowSelected?: (row: TData) => boolean;
  getRowId?: (row: TData, index: number) => string;
  /** 单元格溢出处理：默认禁横向换行，长内容列自行加 whitespace-normal */
  className?: string;
}

export function DataTable<TData>({
  columns,
  data,
  loading = false,
  error = null,
  emptyMessage,
  searchPlaceholder,
  filters,
  actions,
  initialSorting,
  pageSize = 20,
  manual,
  expandedContent,
  isExpanded,
  onRowClick,
  isRowSelected,
  getRowId,
  className,
}: DataTableProps<TData>) {
  const { t } = useI18n();
  const [sorting, setSorting] = useState<SortingState>(initialSorting ?? []);
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>({});
  const [globalFilter, setGlobalFilter] = useState('');

  const table = useReactTable({
    data,
    columns,
    state: manual
      ? { sorting, columnVisibility, pagination: { pageIndex: manual.pageIndex - 1, pageSize: 999 } }
      : { sorting, columnVisibility, globalFilter },
    onSortingChange: setSorting,
    onColumnVisibilityChange: setColumnVisibility,
    onGlobalFilterChange: setGlobalFilter,
    getRowId,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getPaginationRowModel: manual ? undefined : getPaginationRowModel(),
    manualPagination: Boolean(manual),
    pageCount: manual ? manual.pageCount : undefined,
    globalFilterFn: 'includesString',
    initialState: { pagination: { pageIndex: 0, pageSize } },
  });

  // 列宽双击适配（Excel 式，全站 DataTable 通用）：双击列头或列分隔线 →
  // 该列展开到当前页全文宽（逐格克隆实测最大内容宽，克隆内解除截断上限）；
  // 已展开的列再双击 → 恢复默认宽（开关式）。与  拖动横滑并存：
  // 展开后总宽超屏由容器横滑兜底。
  const [fitWidths, setFitWidths] = useState<Record<string, number>>({});
  // 双击列头会先触发两次 click 再触发 dblclick：旧守卫只吞掉了双击里的第二次 click，
  // 第一次 click 仍会把排序切一次（2026-12-01 实测缺陷）。改为：每次 click 照常立即下发排序
  // （保证单击排序零延迟），但记下点击序列开始前的排序态；真的等到 dblclick 落地时，
  // 把这把已经执行完的两次排序切换一次性撤销回序列开始前的状态，只让列宽适配生效。
  const sortSnapshotRef = useRef<Record<string, SortingState>>({});
  const sortSnapshotTimerRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  const measureCellWidth = (cell: HTMLElement, tableClass: string): number => {
    const mTable = document.createElement('table');
    mTable.className = tableClass;
    mTable.style.cssText = 'position:absolute;visibility:hidden;left:-9999px;top:0;width:auto;table-layout:auto;';
    const mBody = document.createElement('tbody');
    const mRow = document.createElement('tr');
    const clone = cell.cloneNode(true) as HTMLElement;
    clone.removeAttribute('style');
    clone.querySelectorAll('*').forEach((el) => {
      (el as HTMLElement).style.maxWidth = 'none';
    });
    mRow.appendChild(clone);
    mBody.appendChild(mRow);
    mTable.appendChild(mBody);
    document.body.appendChild(mTable);
    const w = clone.offsetWidth;
    mTable.remove();
    return w;
  };
  const toggleFitColumn = (th: HTMLElement, colId: string) => {
    if (fitWidths[colId]) {
      setFitWidths((prev) => {
        const next = { ...prev };
        delete next[colId];
        return next;
      });
      return;
    }
    const tableEl = th.closest('table');
    if (!tableEl) return;
    const idx = (th as HTMLTableCellElement).cellIndex;
    const visibleCols = tableEl.querySelectorAll('thead th').length;
    let w = measureCellWidth(th, tableEl.className);
    tableEl.querySelectorAll('tbody tr').forEach((tr) => {
      if (tr.children.length === visibleCols) {
        const td = tr.children[idx] as HTMLElement | undefined;
        if (td) w = Math.max(w, measureCellWidth(td, tableEl.className));
      }
    });
    const fitted = Math.min(Math.ceil(w) + 2, 1200);
    setFitWidths((prev) => ({ ...prev, [colId]: fitted }));
  };

  const colCount = table.getAllLeafColumns().length;
  const hasToolbar = Boolean(searchPlaceholder || filters || actions);
  const clientPaging = !manual && table.getPageCount() > 1;

  return (
    <div className={cn('module-card flex flex-col p-4', className)} data-skeleton="ledger-table">
      {hasToolbar && (
        <div className="mb-3.5 flex flex-wrap items-center gap-2">
          {searchPlaceholder && (
            <div className="relative">
              <Search className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2" />
              <Input
                value={globalFilter}
                onChange={(e) => setGlobalFilter(e.target.value)}
                placeholder={searchPlaceholder}
                className="h-9 w-64 rounded-xl pl-8"
              />
            </div>
          )}
          {filters}
          <div className="ml-auto flex items-center gap-2">
            {actions}
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="sm" title={t('dt.columnsTitle')}>
                  <SlidersHorizontal /> {t('dt.columns')}
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-44">
                <DropdownMenuLabel>{t('dt.columnsLabel')}</DropdownMenuLabel>
                {table
                  .getAllLeafColumns()
                  .filter((c) => c.getCanHide() && c.id)
                  .map((c) => (
                    <DropdownMenuCheckboxItem
                      key={c.id}
                      checked={c.getIsVisible()}
                      onCheckedChange={(v) => c.toggleVisibility(Boolean(v))}
                      onSelect={(e) => e.preventDefault()}
                      className="capitalize"
                    >
                      {typeof c.columnDef.meta === 'object' && c.columnDef.meta && 'label' in (c.columnDef.meta as object)
                        ? String((c.columnDef.meta as { label: unknown }).label)
                        : c.id}
                    </DropdownMenuCheckboxItem>
                  ))}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      )}

      <div className="overflow-hidden rounded-2xl border border-border bg-card">
        <Table>
          <TableHeader>
            {table.getHeaderGroups().map((hg) => (
              <TableRow key={hg.id} className="bg-[var(--secondary)] hover:bg-[var(--secondary)]">
                {hg.headers.map((header) => {
                  const canSort = header.column.getCanSort();
                  const dir = header.column.getIsSorted();
                  return (
                    <TableHead
                      key={header.id}
                      className="relative"
                      style={{
                        width: fitWidths[header.column.id] ?? (header.getSize() !== 150 ? header.getSize() : undefined),
                        minWidth: fitWidths[header.column.id],
                      }}
                      onDoubleClick={(e) => {
                        const colId = header.column.id;
                        const snap = sortSnapshotRef.current[colId];
                        if (snap) {
                          // 真正构成双击：把序列开始前的排序态还原，撤销两次 click 已下发的切换
                          setSorting(snap);
                          const timer = sortSnapshotTimerRef.current[colId];
                          if (timer) clearTimeout(timer);
                          delete sortSnapshotRef.current[colId];
                          delete sortSnapshotTimerRef.current[colId];
                        }
                        toggleFitColumn(e.currentTarget as HTMLElement, colId);
                      }}
                    >
                      {header.isPlaceholder ? null : canSort ? (
                        <button
                          type="button"
                          onClick={(e) => {
                            const colId = header.column.id;
                            if (!(colId in sortSnapshotRef.current)) {
                              // 点击序列的第一次 click：记下这一刻的排序态，供后续真双击撤销
                              sortSnapshotRef.current[colId] = sorting;
                            }
                            const prevTimer = sortSnapshotTimerRef.current[colId];
                            if (prevTimer) clearTimeout(prevTimer);
                            // 双击判定窗口过后仍未被 onDoubleClick 消费，说明是单击：清掉快照
                            sortSnapshotTimerRef.current[colId] = setTimeout(() => {
                              delete sortSnapshotRef.current[colId];
                              delete sortSnapshotTimerRef.current[colId];
                            }, 400);
                            const sortHandler = header.column.getToggleSortingHandler();
                            if (sortHandler) sortHandler(e);
                          }}
                          className="flex cursor-pointer items-center gap-1 hover:text-foreground"
                        >
                          {flexRender(header.column.columnDef.header, header.getContext())}
                          {dir === 'asc' ? (
                            <ArrowUp className="size-3" />
                          ) : dir === 'desc' ? (
                            <ArrowDown className="size-3" />
                          ) : (
                            <ChevronsUpDown className="size-3 opacity-40" />
                          )}
                        </button>
                      ) : (
                        flexRender(header.column.columnDef.header, header.getContext())
                      )}
                      <span
                        aria-hidden
                        title={t('dt.fitHint')}
                        className="absolute top-0 right-0 h-full w-2 cursor-col-resize"
                        onDoubleClick={(e) => {
                          e.stopPropagation();
                          const th = (e.currentTarget as HTMLElement).closest('th');
                          if (th) toggleFitColumn(th as HTMLElement, header.column.id);
                        }}
                      />
                    </TableHead>
                  );
                })}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody>
            {error ? (
              <TableRow>
                <TableCell colSpan={colCount} className="p-0">
                  <Alert variant="destructive" className="rounded-none border-x-0 border-b-0">
                    <AlertDescription>{error}</AlertDescription>
                  </Alert>
                </TableCell>
              </TableRow>
            ) : loading ? (
              Array.from({ length: 5 }).map((_, i) => (
                <TableRow key={`sk-${i}`}>
                  {table.getAllLeafColumns().map((c, j) => (
                    <TableCell key={c.id}>
                      <Skeleton className="h-4 w-full max-w-32" style={j === 0 ? { minWidth: 40 } : undefined} />
                    </TableCell>
                  ))}
                </TableRow>
              ))
            ) : table.getRowModel().rows.length === 0 ? (
              <TableRow>
                <TableCell colSpan={colCount} className="text-muted-foreground h-28 text-center">
                  {emptyMessage ?? t('dt.empty')}
                </TableCell>
              </TableRow>
            ) : (
              table.getRowModel().rows.map((row) => {
                const expanded = expandedContent && isExpanded?.(row.original);
                const selected = Boolean(isRowSelected?.(row.original));
                return (
                  <Fragment key={row.id}>
                    <TableRow
                      data-state={expanded || selected ? 'selected' : undefined}
                      className={onRowClick ? 'cursor-pointer' : undefined}
                      onClick={onRowClick ? () => onRowClick(row.original) : undefined}
                    >
                      {row.getVisibleCells().map((cell) => (
                        <TableCell
                          key={cell.id}
                          style={
                            fitWidths[cell.column.id]
                              ? { width: fitWidths[cell.column.id], minWidth: fitWidths[cell.column.id] }
                              : undefined
                          }
                        >
                          {flexRender(cell.column.columnDef.cell, cell.getContext())}
                        </TableCell>
                      ))}
                    </TableRow>
                    {expanded && (
                      <TableRow className="hover:bg-transparent">
                        <TableCell colSpan={colCount} className="bg-[var(--surface-input)] px-5 py-3.5">
                          {expandedContent(row.original)}
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                );
              })
            )}
          </TableBody>
        </Table>
      </div>

      {(manual || clientPaging) && !loading && (
        <div className="text-muted-foreground mt-3 flex items-center gap-3 text-xs">
          <span>
            {t('dt.total', { n: manual ? manual.total : table.getFilteredRowModel().rows.length })}
            {searchPlaceholder && globalFilter ? t('dt.filtered') : ''}
          </span>
          <span className="ml-auto flex items-center gap-1">
            <Button
              variant="outline"
              size="icon"
              className="size-7"
              disabled={manual ? manual.pageIndex <= 1 : !table.getCanPreviousPage()}
              onClick={() => (manual ? manual.onPageChange(manual.pageIndex - 1) : table.previousPage())}
            >
              <ChevronLeft />
            </Button>
            <span className="tabular-nums">
              {t('dt.page', {
                a: manual ? manual.pageIndex : table.getState().pagination.pageIndex + 1,
                b: manual ? Math.max(1, manual.pageCount) : Math.max(1, table.getPageCount()),
              })}
            </span>
            <Button
              variant="outline"
              size="icon"
              className="size-7"
              disabled={manual ? manual.pageIndex >= manual.pageCount : !table.getCanNextPage()}
              onClick={() => (manual ? manual.onPageChange(manual.pageIndex + 1) : table.nextPage())}
            >
              <ChevronRight />
            </Button>
          </span>
        </div>
      )}
      {clientPaging && !loading && (
        <span className="text-muted-foreground mt-2 text-xs">{t('dt.pageSize', { n: pageSize })}</span>
      )}
    </div>
  );
}
