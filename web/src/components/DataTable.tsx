import * as Menu from '@radix-ui/react-dropdown-menu'
import { Check, ChevronDown, ChevronLeft, ChevronRight, type LucideIcon } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { cn } from '@/lib/utils'

const PAGE_SIZES = [10, 25, 50]
const SIZE_KEY = 'table-page-size'

function storedSize() {
  try {
    const size = Number(localStorage.getItem(SIZE_KEY))
    return PAGE_SIZES.includes(size) ? size : PAGE_SIZES[0]
  } catch {
    return PAGE_SIZES[0]
  }
}

export type Column = { label: string; icon?: LucideIcon; className?: string; right?: boolean }
export type Row = { key: string | number; cells: ReactNode[]; onClick?: () => void }

// OpenOxide scrollbar offset: vertical track starts directly under the h-9 header.
const SCROLLBAR_BELOW_HEAD = [
  'supports-[selector(::-webkit-scrollbar)]:[scrollbar-color:auto]!',
  'supports-[selector(::-webkit-scrollbar)]:[scrollbar-width:auto]!',
  '[&::-webkit-scrollbar]:h-2! [&::-webkit-scrollbar]:w-2!',
  '[&::-webkit-scrollbar-track:vertical]:mt-9',
  '[&::-webkit-scrollbar-thumb]:rounded-full [&::-webkit-scrollbar-thumb]:bg-input',
].join(' ')

// OpenOxide header surface: solid tint at rest, frosted glass once rows pass beneath it.
const HEAD_SURFACE = [
  'bg-[color-mix(in_srgb,var(--color-foreground)_3%,var(--color-background))] transition-[background-color,box-shadow] duration-200',
  'group-data-[scrolled]/table:bg-[color-mix(in_srgb,color-mix(in_srgb,var(--color-foreground)_5%,var(--color-background))_60%,transparent)]',
  'group-data-[scrolled]/table:shadow-[0_1px_0_var(--color-border),0_6px_16px_-8px_rgb(0_0_0/0.25)]',
  'group-data-[scrolled]/table:backdrop-blur-md group-data-[scrolled]/table:backdrop-saturate-150',
].join(' ')

const TH =
  'relative h-9 border-r-[0.5px] border-b-[0.5px] border-b-border border-r-edge pr-4 pl-3 align-middle text-xs/4 font-medium whitespace-nowrap text-muted-foreground select-none first:pl-5 last:border-r-0 last:pr-5'
const TD =
  'overflow-hidden border-r-[0.5px] border-b-[0.5px] border-edge py-2 pr-4 pl-3 align-middle text-[13px]/5 whitespace-nowrap text-foreground/90 tabular-nums first:pl-5 last:border-r-0 last:pr-5'
const PAGER_NUM =
  'flex h-7 min-w-7 items-center justify-center rounded-md px-2 text-xs transition-colors duration-150 tabular-nums'
const PAGER_IDLE =
  'border border-transparent text-muted-foreground hover:border-border hover:bg-muted hover:text-foreground'
const PAGER_EDGE =
  'flex h-7 items-center justify-center gap-1 rounded-md border border-border bg-background px-2 text-xs text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground disabled:pointer-events-none disabled:opacity-40'

/** Page numbers, 1-based, with gaps once there are more than seven. */
function pageItems(current: number, total: number) {
  if (total <= 7) return Array.from({ length: total }, (_, i) => i + 1)
  const from = Math.max(2, current - 1)
  const to = Math.min(total - 1, current + 1)
  return [
    1,
    ...(from > 2 ? ['before' as const] : []),
    ...Array.from({ length: to - from + 1 }, (_, i) => from + i),
    ...(to < total - 1 ? ['after' as const] : []),
    total,
  ]
}

/** OpenOxide-style framed, ruled table. Full tables fill remaining viewport height and pin pagination at the bottom. */
export function Table({
  columns,
  rows,
  empty,
  itemLabel,
  resetKey = '',
  chevron,
  compact,
  className,
}: {
  columns: Column[]
  rows: Row[]
  empty?: string
  /** Optional plural label for the footer count, e.g. "clients". */
  itemLabel?: string
  /** Search and filter values: a change goes back to the first page, new data does not. */
  resetKey?: string
  /** Rows open something: adds a trailing arrow. */
  chevron?: boolean
  /** A short preview: no pagination bar and auto height. */
  compact?: boolean
  className?: string
}) {
  const [size, setSize] = useState(storedSize)
  const [at, setAt] = useState({ key: resetKey, page: 0 })
  const pages = Math.max(1, Math.ceil(rows.length / size))
  const page = Math.min(at.key === resetKey ? at.page : 0, pages - 1)
  const start = page * size
  const shown = compact ? rows : rows.slice(start, start + size)

  useEffect(() => {
    if (at.key !== resetKey || at.page !== page) setAt({ key: resetKey, page })
  }, [at.key, at.page, resetKey, page])

  const go = (next: number) => setAt({ key: resetKey, page: Math.max(0, Math.min(next, pages - 1)) })
  const resize = (next: number) => {
    setSize(next)
    try {
      localStorage.setItem(SIZE_KEY, String(next))
    } catch {
      // Storage may be unavailable in private browsing.
    }
    go(0)
  }

  // Separate overlaid header for full tables so rows scroll behind the frosted surface.
  const rootRef = useRef<HTMLDivElement>(null)
  const headScrollRef = useRef<HTMLDivElement>(null)
  const headTableRef = useRef<HTMLTableElement>(null)
  const bodyScrollRef = useRef<HTMLDivElement>(null)
  const bodyTableRef = useRef<HTMLTableElement>(null)
  const [gutter, setGutter] = useState(0)
  const [headHeight, setHeadHeight] = useState(36)
  const [columnSizes, setColumnSizes] = useState<number[]>([])

  const syncScroll = () => {
    const body = bodyScrollRef.current
    const head = headScrollRef.current
    if (body && head) head.scrollLeft = body.scrollLeft
  }
  const markScrolled = () => {
    const body = bodyScrollRef.current
    if (body) rootRef.current?.toggleAttribute('data-scrolled', body.scrollTop > 0)
  }

  useLayoutEffect(() => {
    if (compact) return
    const measure = () => {
      const body = bodyScrollRef.current
      const headTable = headTableRef.current
      const row = headTable?.tHead?.rows[0]
      if (!body || body.offsetWidth === 0) return
      const nextGutter = body.offsetWidth - body.clientWidth
      setGutter((prev) => (prev === nextGutter ? prev : nextGutter))
      if (!row || !headTable) return
      const nextHeight = headTable.offsetHeight
      setHeadHeight((prev) => (prev === nextHeight ? prev : nextHeight))
      const sizes = Array.from(row.cells)
        .map((cell) => cell.getBoundingClientRect().width)
        .filter((w) => w > 0)
      setColumnSizes((prev) =>
        prev.length === sizes.length && prev.every((w, i) => Math.abs(w - sizes[i]) < 0.01) ? prev : sizes,
      )
      syncScroll()
      markScrolled()
    }
    measure()
    const observer = new ResizeObserver(measure)
    ;[bodyScrollRef.current, bodyTableRef.current, headTableRef.current].forEach((el) => el && observer.observe(el))
    return () => observer.disconnect()
  }, [compact, columns, chevron, rows.length])

  const headerRow = (
    <tr>
      {columns.map(({ label, icon: Icon, className, right }) => (
        <th key={label} scope="col" className={cn(TH, compact && 'bg-[color-mix(in_srgb,var(--color-foreground)_3%,var(--color-background))]', right && 'text-right', className)}>
          <span className={cn('flex min-w-0 items-center gap-1.5 overflow-hidden', right && 'justify-end')}>
            {Icon && <Icon aria-hidden className="size-3.5 shrink-0 text-muted-foreground/75" />}
            <span className="truncate">{label}</span>
          </span>
        </th>
      ))}
      {chevron && (
        <th scope="col" className={cn(TH, compact && 'bg-[color-mix(in_srgb,var(--color-foreground)_3%,var(--color-background))]', 'w-11 pr-3 pl-3')}>
          <span className="sr-only">Details</span>
        </th>
      )}
    </tr>
  )

  const tableClass = 'w-full table-fixed border-separate border-spacing-0 text-left'

  return (
    <div
      ref={rootRef}
      data-slot="data-table"
      className={cn(
        'group/table relative flex w-full min-w-0 flex-col overflow-hidden rounded-xl border border-border/70 bg-card/40',
        !compact && 'min-h-80 flex-1 justify-between',
        className,
      )}
    >
      {compact ? (
        <div className="min-h-0 min-w-0 flex-1 overflow-auto">
          <table className={tableClass}>
            <thead className="sticky top-0 z-10">{headerRow}</thead>
            <tbody>
              {shown.map((row) => (
                <tr
                  key={row.key}
                  onClick={row.onClick}
                  className={cn(
                    'group/row transition-colors duration-100 hover:bg-hover [&:last-child>td]:border-b-0',
                    row.onClick && 'cursor-pointer',
                  )}
                >
                  {row.cells.map((cell, i) => (
                    <td
                      key={i}
                      title={typeof cell === 'string' || typeof cell === 'number' ? String(cell) : undefined}
                      className={cn(TD, 'h-10', columns[i].right && 'text-right', columns[i].className)}
                    >
                      <div className="min-w-0 truncate">
                        {row.onClick && i === 0 ? (
                          <button type="button" className="block w-full truncate text-left font-medium">
                            {cell}
                          </button>
                        ) : (
                          cell
                        )}
                      </div>
                    </td>
                  ))}
                  {chevron && (
                    <td className={cn(TD, 'h-10 w-11 pr-3 pl-3 text-center')}>
                      <ChevronRight aria-hidden className="mx-auto size-4 text-muted-foreground/70 transition-colors group-hover/row:text-primary" />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          {!rows.length && empty && (
            <p className="px-5 py-10 text-center text-xs text-muted-foreground">{empty}</p>
          )}
        </div>
      ) : (
        <div className="relative flex min-h-0 w-full min-w-0 flex-1 flex-col">
          <div data-slot="table-head" className={cn('pointer-events-none absolute inset-x-0 top-0 z-10 flex', HEAD_SURFACE)}>
            <div ref={headScrollRef} className="pointer-events-auto min-w-0 flex-1 overflow-hidden">
              <table ref={headTableRef} className={tableClass}>
                <thead>{headerRow}</thead>
              </table>
            </div>
            {gutter > 0 && <div aria-hidden style={{ width: gutter }} className="shrink-0 border-b-[0.5px] border-border" />}
          </div>
          <div
            ref={bodyScrollRef}
            onScroll={() => {
              markScrolled()
              syncScroll()
            }}
            style={{ paddingTop: headHeight, scrollPaddingTop: headHeight }}
            className={cn('flex min-h-0 w-full min-w-0 flex-1 flex-col overflow-auto', SCROLLBAR_BELOW_HEAD)}
          >
            {rows.length > 0 ? (
              <table ref={bodyTableRef} className={tableClass}>
                {columnSizes.length > 0 && (
                  <colgroup>
                    {columnSizes.map((w, i) => (
                      <col key={i} style={{ width: w }} />
                    ))}
                  </colgroup>
                )}
                <tbody>
                  {shown.map((row) => (
                    <tr
                      key={row.key}
                      onClick={row.onClick}
                      className={cn(
                        'group/row transition-colors duration-100 hover:bg-hover [&:last-child>td]:border-b-border',
                        row.onClick && 'cursor-pointer',
                      )}
                    >
                      {row.cells.map((cell, i) => (
                        <td
                          key={i}
                          title={typeof cell === 'string' || typeof cell === 'number' ? String(cell) : undefined}
                          className={cn(TD, 'h-14', columns[i].right && 'text-right', columns[i].className)}
                        >
                          <div className="min-w-0 truncate">
                            {row.onClick && i === 0 ? (
                              <button type="button" className="block w-full truncate text-left font-medium text-foreground">
                                {cell}
                              </button>
                            ) : (
                              cell
                            )}
                          </div>
                        </td>
                      ))}
                      {chevron && (
                        <td className={cn(TD, 'h-14 w-11 pr-3 pl-3 text-center')}>
                          <ChevronRight aria-hidden className="mx-auto size-4 text-muted-foreground/70 transition-colors group-hover/row:text-primary" />
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              empty && (
                <div className="flex flex-1 items-center justify-center px-5 py-12 text-center text-xs text-muted-foreground">
                  {empty}
                </div>
              )
            )}
          </div>
        </div>
      )}

      {!compact && rows.length > 0 && (
        <nav
          aria-label="Table pagination"
          className="flex shrink-0 flex-wrap items-center justify-between gap-x-3 gap-y-2 border-t-[0.5px] border-border px-3.5 py-2.5 text-[13px]/5 text-muted-foreground tabular-nums sm:px-5"
        >
          <div className="flex min-w-0 items-center gap-2.5 sm:gap-3">
            <Menu.Root modal={false}>
              <Menu.Trigger
                aria-label="Rows per page"
                className="flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-xs font-medium text-foreground transition-colors duration-150 hover:bg-muted"
              >
                <span className="text-muted-foreground">Show</span>
                <span className="tabular-nums">{size}</span>
                <ChevronDown aria-hidden className="size-3.5 text-muted-foreground" />
              </Menu.Trigger>
              <Menu.Portal>
                <Menu.Content
                  align="start"
                  sideOffset={6}
                  className="popup-pop z-50 min-w-28 rounded-xl border border-border bg-popover p-1 shadow-[0_2px_4px_-1px_rgba(0,0,0,0.05),0_12px_28px_-6px_rgba(0,0,0,0.14)]"
                >
                  {PAGE_SIZES.map((n) => (
                    <Menu.Item
                      key={n}
                      onSelect={() => resize(n)}
                      className="flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-xs outline-none! select-none tabular-nums data-[highlighted]:bg-muted"
                    >
                      {n} rows
                      {n === size && <Check className="size-3.5 text-primary" />}
                    </Menu.Item>
                  ))}
                </Menu.Content>
              </Menu.Portal>
            </Menu.Root>
            <span role="status" aria-live="polite" className="truncate whitespace-nowrap text-xs sm:text-[13px]/5">
              <span className="max-sm:hidden">Showing </span>
              {start + 1}–{start + shown.length} of {rows.length}
              {itemLabel && <span className="max-sm:hidden"> {itemLabel}</span>}
            </span>
          </div>
          <div className="ml-auto flex items-center gap-1">
            <button
              type="button"
              aria-label="Previous page"
              disabled={page === 0}
              onClick={() => go(page - 1)}
              className={PAGER_EDGE}
            >
              <ChevronLeft className="size-3.5" />
              Prev
            </button>
            {pageItems(page + 1, pages).map((item) =>
              typeof item === 'string' ? (
                <span key={item} className="px-1.5 text-xs text-muted-foreground select-none max-sm:hidden">
                  …
                </span>
              ) : (
                <button
                  key={item}
                  type="button"
                  aria-current={item === page + 1 ? 'page' : undefined}
                  onClick={() => go(item - 1)}
                  className={cn(
                    PAGER_NUM,
                    'max-sm:hidden',
                    item === page + 1 ? 'bg-primary font-medium text-primary-foreground' : PAGER_IDLE,
                  )}
                >
                  {item}
                </button>
              ),
            )}
            <button
              type="button"
              aria-label="Next page"
              disabled={page >= pages - 1}
              onClick={() => go(page + 1)}
              className={PAGER_EDGE}
            >
              Next
              <ChevronRight className="size-3.5" />
            </button>
          </div>
        </nav>
      )}
    </div>
  )
}
