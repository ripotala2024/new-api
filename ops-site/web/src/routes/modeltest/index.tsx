import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/modeltest/')({
  component: ModelTestPage,
})

function ModelTestPage() {
  return <h1 className="text-2xl font-bold">模型测试 (placeholder)</h1>
}
