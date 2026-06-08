import { useMemo, useState } from 'react'
import * as Icons from 'lucide-react'
import { Globe } from 'lucide-react'
import { type ColumnDef } from '@tanstack/react-table'
import {
  type PortalLink,
  type CreatePortalLinkInput,
  type UpdatePortalLinkInput,
  usePortalLinksAdmin,
  useCreatePortalLink,
  useUpdatePortalLink,
  useDeletePortalLink,
} from '@/api/portalLinks'
import { EditModal } from './EditModal'
import { notify } from '@/lib/notify'
import { confirm } from '@/lib/confirm'
import { DataTable } from '@/components/composite/DataTable'
import { Button } from '@/components/ui/button'

export function AdminPage() {
  const { data: links = [], isLoading, error } = usePortalLinksAdmin()
  const createMut = useCreatePortalLink()
  const updateMut = useUpdatePortalLink()
  const deleteMut = useDeletePortalLink()

  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<PortalLink | undefined>(undefined)

  function openNew() {
    setEditing(undefined)
    setModalOpen(true)
  }

  function openEdit(pl: PortalLink) {
    setEditing(pl)
    setModalOpen(true)
  }

  async function handleModalSubmit(input: CreatePortalLinkInput | UpdatePortalLinkInput) {
    if (editing) {
      await updateMut.mutateAsync({ id: editing.id, input: input as UpdatePortalLinkInput })
      notify.success('已更新')
    } else {
      await createMut.mutateAsync(input as CreatePortalLinkInput)
      notify.success('已创建')
    }
  }

  async function toggleEnabled(pl: PortalLink) {
    try {
      await updateMut.mutateAsync({ id: pl.id, input: { enabled: !pl.enabled } })
      notify.success(pl.enabled ? '已禁用' : '已启用')
    } catch {
      notify.error('操作失败')
    }
  }

  async function handleDelete(pl: PortalLink) {
    const ok = await confirm({
      title: '确认删除',
      message: `确定要删除 "${pl.name}" 吗？此操作为软删除，数据仍可恢复。`,
      confirmText: '删除',
      cancelText: '取消',
    })
    if (!ok) return
    try {
      await deleteMut.mutateAsync(pl.id)
      notify.success('已删除')
    } catch {
      notify.error('删除失败')
    }
  }

  if (error) {
    notify.error('加载 Portal 链接失败')
  }

  const columns = useMemo<ColumnDef<PortalLink>[]>(
    () => [
      {
        accessorKey: 'name',
        header: '名称',
        enableSorting: false,
        cell: ({ row }) => {
          const pl = row.original
          const iconMap = Icons as unknown as Record<string, React.ComponentType<{ className?: string }>>
          const IconComponent = pl.icon ? (iconMap[pl.icon] ?? Globe) : null
          return (
            <div className="flex items-center gap-2 font-medium text-slate-900">
              {IconComponent && <IconComponent className="w-4 h-4 text-slate-500" />}
              {pl.name}
            </div>
          )
        },
      },
      {
        accessorKey: 'url',
        header: 'URL',
        enableSorting: false,
        cell: ({ row }) => (
          <a
            href={row.original.url}
            target="_blank"
            rel="noopener noreferrer"
            className="block max-w-xs truncate text-blue-600 hover:underline"
            title={row.original.url}
          >
            {row.original.url}
          </a>
        ),
      },
      {
        accessorKey: 'category',
        header: '分类',
        enableSorting: false,
        cell: ({ row }) => <span className="text-slate-600">{row.original.category}</span>,
      },
      {
        accessorKey: 'display_order',
        header: '排序',
        enableSorting: false,
        cell: ({ row }) => <span className="text-slate-600">{row.original.display_order}</span>,
      },
      {
        accessorKey: 'enabled',
        header: '启用',
        enableSorting: false,
        cell: ({ row }) => {
          const pl = row.original
          return (
            <button
              role="switch"
              aria-checked={pl.enabled}
              aria-label={pl.enabled ? '禁用' : '启用'}
              onClick={() => toggleEnabled(pl)}
              disabled={updateMut.isPending}
              className={`relative inline-flex h-5 w-9 items-center rounded-full transition-colors focus:outline-none focus:ring-2 focus:ring-blue-500 focus:ring-offset-1 disabled:opacity-50 ${
                pl.enabled ? 'bg-blue-600' : 'bg-slate-200'
              }`}
            >
              <span
                className={`inline-block h-3 w-3 transform rounded-full bg-white transition-transform ${
                  pl.enabled ? 'translate-x-5' : 'translate-x-1'
                }`}
              />
            </button>
          )
        },
      },
      {
        id: 'actions',
        header: '操作',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="flex items-center gap-2">
            <Button variant="link" size="sm" onClick={() => openEdit(row.original)}>编辑</Button>
            <Button
              variant="link"
              size="sm"
              className="text-red-600"
              disabled={deleteMut.isPending}
              onClick={() => handleDelete(row.original)}
            >
              删除
            </Button>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [updateMut.isPending, deleteMut.isPending],
  )

  return (
    <div className="min-h-screen bg-slate-50 p-8">
      <div className="max-w-6xl mx-auto">
        <div className="flex items-center justify-between mb-6">
          <h1 className="text-2xl font-bold text-slate-900">Portal 链接管理</h1>
          <Button onClick={openNew}>+ 新增</Button>
        </div>

        <div className="bg-white rounded-lg border border-slate-200 overflow-hidden">
          <DataTable
            columns={columns}
            data={links}
            rowKey={(r) => r.id}
            loading={isLoading}
            emptyMessage="暂无 Portal 链接"
          />
        </div>

        <p className="mt-3 text-xs text-slate-400">
          共 {links.length} 条（含已禁用）
        </p>
      </div>

      <EditModal
        open={modalOpen}
        initial={editing}
        onClose={() => setModalOpen(false)}
        onSubmit={handleModalSubmit}
      />
    </div>
  )
}
