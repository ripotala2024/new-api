import { Link, createFileRoute } from '@tanstack/react-router'
import { ShieldAlert } from 'lucide-react'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
})

function ForbiddenPage() {
  const MAIN_STATION_URL = import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:3000'

  return (
    <div className="flex items-center justify-center min-h-screen bg-slate-50">
      <div className="text-center space-y-6 max-w-md">
        <ShieldAlert className="w-16 h-16 mx-auto text-red-500" />
        <h1 className="text-2xl font-bold text-slate-900">权限不足</h1>
        <p className="text-slate-600">
          当前账号没有访问 ops-site 的权限。
          <br />
          需要管理员角色（role ≥ 10）才能访问。
        </p>
        <div className="space-y-3">
          <a
            href={`${MAIN_STATION_URL}/user`}
            className="block px-4 py-2 bg-blue-600 text-white rounded-lg hover:bg-blue-700"
          >
            前往主站个人中心
          </a>
          <Link
            to="/"
            className="block px-4 py-2 text-slate-600 hover:text-slate-900"
          >
            返回首页
          </Link>
        </div>
      </div>
    </div>
  )
}
