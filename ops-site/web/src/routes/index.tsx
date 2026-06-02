import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/')({
  component: Home,
})

function Home() {
  return (
    <div>
      <h1 className="text-3xl font-bold text-slate-900 mb-4">ops-site V1 dev mode</h1>
      <p className="text-slate-600">环境就绪</p>
    </div>
  )
}
