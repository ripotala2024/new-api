import { useState, type ReactNode } from 'react'
import { useNarrow } from '../lib/useMediaQuery'
import { Icon } from './Icon'
import { Empty, Skeleton, cx } from './ui'

// 表格：PC 为分析站样式的表格；窄屏（<768px）改为卡片，列归属沿用旧页 OpsTable 的 mobile 字段：
// - primary：卡片主行，第一个作标题，其余靠右作数值并带列名；
// - secondary：徽章行；
// - fold（缺省）：「详情」折叠区，一列都不丢；
// - hidden：窄屏不显示（只用于与其他列重复的信息，例如操作列已在卡片底部给出）。
// 没有 primary 列时，把第一个折叠列升为标题，并显示其列名。

export type Column<T> = {
  key: string
  title: ReactNode
  render?: (row: T, index: number) => ReactNode
  align?: 'left' | 'right' | 'center'
  width?: string
  className?: string
  wrap?: boolean
  mobile?: 'primary' | 'secondary' | 'fold' | 'hidden'
  sortable?: boolean
}

export type SortState = { key: string; dir: 'asc' | 'desc' }

function cellOf<T>(column: Column<T>, row: T, index: number): ReactNode {
  if (column.render) return column.render(row, index)
  const value = (row as Record<string, unknown>)[column.key]
  if (value === null || value === undefined || value === '') return '—'
  return String(value)
}

function layers<T>(columns: Column<T>[]) {
  const visible = columns.filter((column) => column.mobile !== 'hidden')
  const primary = visible.filter((column) => column.mobile === 'primary')
  const secondary = visible.filter((column) => column.mobile === 'secondary')
  const fold = visible.filter((column) => column.mobile !== 'primary' && column.mobile !== 'secondary')
  if (primary.length) return { primary, secondary, fold, titleFromFold: false }
  return { primary: fold.slice(0, 1), secondary, fold: fold.slice(1), titleFromFold: true }
}

function CardList<T>({
  rows,
  columns,
  rowKey,
  actions,
  onRowClick,
}: {
  rows: T[]
  columns: Column<T>[]
  rowKey: (row: T, index: number) => string
  actions?: (row: T) => ReactNode
  onRowClick?: (row: T) => void
}) {
  const [open, setOpen] = useState<Record<string, boolean>>({})
  const layer = layers(columns)
  const titleColumn = layer.primary[0]
  return (
    <div className="divide-y divide-line">
      {rows.map((row, index) => {
        const key = rowKey(row, index)
        const expanded = Boolean(open[key])
        return (
          <div key={key} className="space-y-2 px-4 py-3">
            <div
              className={cx('flex items-start justify-between gap-3', onRowClick && 'cursor-pointer')}
              onClick={onRowClick ? () => onRowClick(row) : undefined}
            >
              {titleColumn && (
                <div className="min-w-0">
                  <div className="font-medium break-words">{cellOf(titleColumn, row, index)}</div>
                  {layer.titleFromFold && <div className="mt-0.5 text-xs text-muted">{titleColumn.title}</div>}
                </div>
              )}
              <div className="ops-mobile-card-metrics flex shrink-0 gap-4 text-right">
                {layer.primary.slice(1).map((column) => (
                  <div key={column.key}>
                    <div className="num font-semibold">{cellOf(column, row, index)}</div>
                    <div className="text-[11px] text-muted">{column.title}</div>
                  </div>
                ))}
              </div>
            </div>
            {layer.secondary.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {layer.secondary.map((column) => (
                  <span key={column.key} className="text-xs">
                    {cellOf(column, row, index)}
                  </span>
                ))}
              </div>
            )}
            {(layer.fold.length > 0 || actions) && (
              <div className="flex flex-wrap items-center justify-end gap-2">
                {actions?.(row)}
                {layer.fold.length > 0 && (
                  <button
                    type="button"
                    className="inline-flex min-h-8 items-center gap-1 text-xs font-medium text-accent"
                    aria-expanded={expanded}
                    onClick={() => setOpen((state) => ({ ...state, [key]: !expanded }))}
                  >
                    {expanded ? '收起' : '详情'}
                    <Icon name="chevronDown" size={14} className={cx('transition', expanded && 'rotate-180')} />
                  </button>
                )}
              </div>
            )}
            {expanded && (
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg bg-slate-50 p-3 text-xs">
                {layer.fold.map((column) => (
                  <div key={column.key} className="min-w-0">
                    <dt className="text-muted">{column.title}</dt>
                    <dd className="mt-0.5 break-words">{cellOf(column, row, index)}</dd>
                  </div>
                ))}
              </dl>
            )}
          </div>
        )
      })}
    </div>
  )
}

export function DataTable<T>({
  rows,
  columns,
  rowKey,
  title,
  showCount = Boolean(title),
  extra,
  empty = '暂无数据',
  loading = false,
  actions,
  actionsTitle = '操作',
  onRowClick,
  sort,
  onSort,
  rowClassName,
  footer,
}: {
  rows: T[]
  columns: Column<T>[]
  rowKey: (row: T, index: number) => string
  title?: ReactNode
  showCount?: boolean
  extra?: ReactNode
  empty?: ReactNode
  loading?: boolean
  actions?: (row: T) => ReactNode
  actionsTitle?: ReactNode
  onRowClick?: (row: T) => void
  sort?: SortState
  onSort?: (key: string) => void
  rowClassName?: (row: T) => string | undefined
  footer?: ReactNode
}) {
  const narrow = useNarrow()
  const head = (title || extra || showCount) && (
    <header className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4">
      <div className="flex items-baseline gap-2">
        {title && <h3 className="text-[15px] font-semibold">{title}</h3>}
        {showCount && rows.length > 0 && <span className="text-xs text-muted">共 {rows.length} 条</span>}
      </div>
      {extra}
    </header>
  )

  let body: ReactNode
  if (loading && !rows.length) {
    body = <Skeleton rows={4} />
  } else if (!rows.length) {
    body = <Empty text={empty} />
  } else if (narrow) {
    body = <CardList rows={rows} columns={columns} rowKey={rowKey} actions={actions} onRowClick={onRowClick} />
  } else {
    body = (
      <div className="scrollbar overflow-x-auto">
        <table>
          <thead>
            <tr>
              {columns.map((column) => {
                const sorted = sort?.key === column.key ? sort.dir : undefined
                return (
                  <th
                    key={column.key}
                    style={column.width ? { width: column.width } : undefined}
                    className={cx(column.align === 'right' && 'text-right', column.align === 'center' && 'text-center', column.className)}
                    aria-sort={sorted === 'asc' ? 'ascending' : sorted === 'desc' ? 'descending' : undefined}
                  >
                    {column.sortable && onSort ? (
                      <button type="button" className="inline-flex items-center gap-1 hover:text-ink" onClick={() => onSort(column.key)}>
                        {column.title}
                        <span aria-hidden="true" className={cx('text-[10px]', !sorted && 'opacity-30')}>
                          {sorted === 'asc' ? '▲' : '▼'}
                        </span>
                      </button>
                    ) : (
                      column.title
                    )}
                  </th>
                )
              })}
              {actions && <th className="sticky right-0 bg-slate-50 text-right">{actionsTitle}</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((row, index) => (
              <tr
                key={rowKey(row, index)}
                className={cx(onRowClick && 'cursor-pointer', rowClassName?.(row))}
                onClick={onRowClick ? () => onRowClick(row) : undefined}
              >
                {columns.map((column) => (
                  <td
                    key={column.key}
                    className={cx(
                      'num',
                      column.align === 'right' && 'text-right',
                      column.align === 'center' && 'text-center',
                      column.wrap && 'whitespace-normal break-words',
                      column.className,
                    )}
                  >
                    {cellOf(column, row, index)}
                  </td>
                ))}
                {actions && (
                  <td className="sticky right-0 bg-white text-right" onClick={(event) => event.stopPropagation()}>
                    <div className="flex justify-end gap-2">{actions(row)}</div>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )
  }

  return (
    <section className="overflow-hidden rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610]">
      {head}
      {body}
      {footer}
    </section>
  )
}
