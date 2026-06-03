import { createFileRoute } from '@tanstack/react-router'
import { ShieldAlert } from 'lucide-react'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
})

function ForbiddenPage() {
  const mainStationURL = (import.meta as any).env?.VITE_MAIN_STATION_URL || 'http://localhost:3000'

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-6">
      <div className="max-w-md w-full bg-white rounded-lg shadow-lg p-8 text-center">
        <ShieldAlert className="w-16 h-16 text-red-500 mx-auto mb-4" />
        <h1 className="text-2xl font-bold text-slate-900 mb-2">权限不足</h1>
        <p className="text-slate-600 mb-6">
          您需要管理员角色才能访问 ops-site。
          <br />
          请联系系统管理员升级权限。
        </p>
        <a
          href={`${mainStationURL}/user/profile`}
          className="inline-block px-4 py-2 bg-blue-600 text-white rounded-lg hover:bg-blue-700 transition-colors"
        >
          前往个人中心
        </a>
      </div>
    </div>
  )
}
