import { createFileRoute, useSearch } from '@tanstack/react-router'
import { ExternalLink } from 'lucide-react'

export const Route = createFileRoute('/portal/')({
  component: PortalPage,
  validateSearch: (search: Record<string, unknown>) => ({
    region: (search.region as string) || 'default',
  }),
})

const regions = [
  { key: 'default', label: '默认' },
  { key: 'domestic', label: '国内' },
  { key: 'overseas', label: '海外' },
]

function PortalPage() {
  const { region } = useSearch({ from: '/portal/' })

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold text-slate-900">管理门户</h1>

      <div className="border-b border-slate-200">
        <div className="flex space-x-8">
          {regions.map((r) => (
            <a
              key={r.key}
              href={`/portal?region=${r.key}`}
              className={`pb-3 px-1 border-b-2 font-medium text-sm transition-colors ${
                region === r.key
                  ? 'border-blue-600 text-blue-600'
                  : 'border-transparent text-slate-500 hover:text-slate-700'
              }`}
            >
              {r.label}
            </a>
          ))}
        </div>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
        <a
          href="https://example.com"
          target="_blank"
          rel="noopener noreferrer"
          className="bg-white rounded-lg shadow p-6 hover:shadow-md transition-shadow flex items-center justify-between"
        >
          <div>
            <h3 className="font-semibold text-slate-900 mb-1">示例链接</h3>
            <p className="text-sm text-slate-500">占位卡片（Story 0.8）</p>
          </div>
          <ExternalLink className="w-5 h-5 text-slate-400" />
        </a>
      </div>

      <p className="text-xs text-slate-400">真实 portal_link 数据由 Epic 6 Story 6.1/6.2 填充</p>
    </div>
  )
}
