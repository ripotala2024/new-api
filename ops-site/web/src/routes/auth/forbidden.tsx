import { createFileRoute } from '@tanstack/react-router'
import { ShieldAlert } from 'lucide-react'
import { BASE_PATH } from '@/lib/env'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
})

function ForbiddenPage() {
  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-6">
      <div className="max-w-md w-full bg-white rounded-lg shadow-lg p-8 text-center">
        <ShieldAlert className="w-16 h-16 text-red-500 mx-auto mb-4" />
        <h1 className="text-2xl font-bold text-slate-900 mb-2">权限不足</h1>
        <p className="text-slate-600 mb-6">
          您需要管理员角色才能访问 ops-site。
          <br />
          请使用管理员账号的令牌登录，或联系系统管理员升级权限。
        </p>
        <a
          href={`${BASE_PATH}/auth/login`}
          className="inline-block px-4 py-2 bg-blue-600 text-white rounded-lg hover:bg-blue-700 transition-colors"
        >
          返回登录页
        </a>
      </div>
    </div>
  )
}
