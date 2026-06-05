import { useState, useEffect } from 'react'
import type { PortalLink, CreatePortalLinkInput } from '@/api/portalLinks'

type Props = {
  open: boolean
  initial?: PortalLink
  onClose: () => void
  onSubmit: (input: CreatePortalLinkInput) => Promise<void>
}

function validateURL(value: string): string | null {
  if (!value.trim()) return 'URL 不能为空'
  try {
    const u = new URL(value)
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return 'URL 必须使用 http 或 https'
    if (!u.host) return 'URL host 不能为空'
    return null
  } catch {
    return 'URL 格式不合法'
  }
}

export function EditModal({ open, initial, onClose, onSubmit }: Props) {
  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [category, setCategory] = useState('')
  const [icon, setIcon] = useState('')
  const [displayOrder, setDisplayOrder] = useState(0)
  const [enabled, setEnabled] = useState(true)
  const [openMode, setOpenMode] = useState<'new_tab' | 'same_tab'>('new_tab')
  const [urlError, setUrlError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (open) {
      setName(initial?.name ?? '')
      setUrl(initial?.url ?? '')
      setCategory(initial?.category ?? '')
      setIcon(initial?.icon ?? '')
      setDisplayOrder(initial?.display_order ?? 0)
      setEnabled(initial?.enabled ?? true)
      setOpenMode(initial?.open_mode ?? 'new_tab')
      setUrlError(null)
    }
  }, [open, initial])

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    const err = validateURL(url)
    if (err) { setUrlError(err); return }
    setSubmitting(true)
    try {
      await onSubmit({
        name: name.trim(),
        url: url.trim(),
        category: category.trim(),
        icon: icon.trim() || undefined,
        display_order: displayOrder,
        open_mode: openMode,
        enabled,
      })
      onClose()
    } finally {
      setSubmitting(false)
    }
  }

  if (!open) return null

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50"
      onClick={(e) => { if (e.target === e.currentTarget) onClose() }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="edit-modal-title"
        className="bg-white rounded-lg shadow-xl w-full max-w-lg mx-4 p-6"
      >
        <h2 id="edit-modal-title" className="text-lg font-semibold text-slate-900 mb-5">
          {initial ? '编辑 Portal 链接' : '新增 Portal 链接'}
        </h2>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1" htmlFor="em-name">
              名称 <span className="text-red-500">*</span>
            </label>
            <input
              id="em-name" type="text" required value={name}
              onChange={(e) => setName(e.target.value)}
              className="w-full border border-slate-300 rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
              placeholder="如：OpenAI 官网"
            />
          </div>

          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1" htmlFor="em-url">
              URL <span className="text-red-500">*</span>
            </label>
            <input
              id="em-url" type="text" required value={url}
              onChange={(e) => { setUrl(e.target.value); if (urlError) setUrlError(null) }}
              onBlur={() => setUrlError(validateURL(url))}
              className={`w-full border rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500 ${urlError ? 'border-red-400' : 'border-slate-300'}`}
              placeholder="https://example.com"
            />
            {urlError && <p className="mt-1 text-xs text-red-600">{urlError}</p>}
          </div>

          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1" htmlFor="em-cat">
              分类 <span className="text-red-500">*</span>
            </label>
            <input
              id="em-cat" type="text" required value={category}
              onChange={(e) => setCategory(e.target.value)}
              className="w-full border border-slate-300 rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
              placeholder="如：工具"
            />
          </div>

          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1" htmlFor="em-icon">
              图标名（可选，使用 lucide-react 图标名）
            </label>
            <input
              id="em-icon" type="text" value={icon}
              onChange={(e) => setIcon(e.target.value)}
              className="w-full border border-slate-300 rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
              placeholder="如：Database / Key / Globe / FileText"
            />
            <p className="mt-1 text-xs text-slate-400">
              图标名取自 <a href="https://lucide.dev/icons/" target="_blank" rel="noopener noreferrer" className="text-blue-600 hover:underline">lucide.dev/icons</a>，区分大小写。找不到时显示默认地球图标。
            </p>
          </div>

          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className="block text-sm font-medium text-slate-700 mb-1" htmlFor="em-order">
                排序权重
              </label>
              <input
                id="em-order" type="number" value={displayOrder}
                onChange={(e) => setDisplayOrder(Number(e.target.value))}
                className="w-full border border-slate-300 rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
              />
            </div>
            <div>
              <label className="block text-sm font-medium text-slate-700 mb-1" htmlFor="em-mode">
                打开方式
              </label>
              <select
                id="em-mode" value={openMode}
                onChange={(e) => setOpenMode(e.target.value as 'new_tab' | 'same_tab')}
                className="w-full border border-slate-300 rounded-md px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
              >
                <option value="new_tab">新标签页</option>
                <option value="same_tab">当前页</option>
              </select>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <input
              id="em-enabled" type="checkbox" checked={enabled}
              onChange={(e) => setEnabled(e.target.checked)}
              className="rounded border-slate-300"
            />
            <label className="text-sm font-medium text-slate-700" htmlFor="em-enabled">
              启用
            </label>
          </div>

          <div className="flex justify-end gap-3 pt-2">
            <button
              type="button" onClick={onClose} disabled={submitting}
              className="px-4 py-2 text-sm font-medium text-slate-700 bg-white border border-slate-300 rounded-md hover:bg-slate-50 disabled:opacity-50"
            >
              取消
            </button>
            <button
              type="submit" disabled={submitting}
              className="px-4 py-2 text-sm font-medium text-white bg-blue-600 rounded-md hover:bg-blue-700 disabled:opacity-50"
            >
              {submitting ? '保存中...' : '保存'}
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}
