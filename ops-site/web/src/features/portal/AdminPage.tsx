import { useState } from 'react'
import * as Icons from 'lucide-react'
import { Globe } from 'lucide-react'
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

  return (
    <div className="min-h-screen bg-slate-50 p-8">
      <div className="max-w-6xl mx-auto">
        <div className="flex items-center justify-between mb-6">
          <h1 className="text-2xl font-bold text-slate-900">Portal 链接管理</h1>
          <button
            onClick={openNew}
            className="px-4 py-2 text-sm font-medium text-white bg-blue-600 rounded-md hover:bg-blue-700"
          >
            + 新增
          </button>
        </div>

        <div className="bg-white rounded-lg border border-slate-200 overflow-hidden">
          {isLoading ? (
            <div className="p-8 text-center text-slate-500">加载中...</div>
          ) : links.length === 0 ? (
            <div className="p-8 text-center text-slate-500">暂无 Portal 链接</div>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="bg-slate-50 border-b border-slate-200 text-left">
                  <th className="px-4 py-3 font-medium text-slate-600">名称</th>
                  <th className="px-4 py-3 font-medium text-slate-600">URL</th>
                  <th className="px-4 py-3 font-medium text-slate-600">分类</th>
                  <th className="px-4 py-3 font-medium text-slate-600">排序</th>
                  <th className="px-4 py-3 font-medium text-slate-600">启用</th>
                  <th className="px-4 py-3 font-medium text-slate-600">操作</th>
                </tr>
              </thead>
              <tbody>
                {links.map((pl) => (
                  <tr
                    key={pl.id}
                    className={`border-b border-slate-100 last:border-0 ${!pl.enabled ? 'opacity-50' : ''}`}
                  >
                    <td className="px-4 py-3 font-medium text-slate-900">
                      <div className="flex items-center gap-2">
                        {pl.icon && (() => {
                          // 与 PortalCard 渲染逻辑保持一致：用 lucide-react 图标名查找；找不到 fallback 到 Globe（review #3）
                          const iconMap = Icons as unknown as Record<string, React.ComponentType<{ className?: string }>>
                          const IconComponent = iconMap[pl.icon] ?? Globe
                          return <IconComponent className="w-4 h-4 text-slate-500" />
                        })()}
                        {pl.name}
                      </div>
                    </td>
                    <td className="px-4 py-3 text-slate-500 max-w-xs truncate">
                      <a
                        href={pl.url}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="text-blue-600 hover:underline"
                        title={pl.url}
                      >
                        {pl.url}
                      </a>
                    </td>
                    <td className="px-4 py-3 text-slate-600">{pl.category}</td>
                    <td className="px-4 py-3 text-slate-600 text-center">{pl.display_order}</td>
                    <td className="px-4 py-3">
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
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex items-center gap-2">
                        <button
                          onClick={() => openEdit(pl)}
                          className="text-sm text-blue-600 hover:text-blue-800 font-medium"
                        >
                          编辑
                        </button>
                        <button
                          onClick={() => handleDelete(pl)}
                          disabled={deleteMut.isPending}
                          className="text-sm text-red-600 hover:text-red-800 font-medium disabled:opacity-50"
                        >
                          删除
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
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
