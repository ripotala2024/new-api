import { useEffect, useState } from 'react'
import { Table, Button, InputNumber, Toast, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Deployment {
  metadata: { name: string; namespace: string }
  spec: {
    replicas: number
    template: {
      spec: {
        containers: { name: string; image: string }[]
      }
    }
  }
  status: { readyReplicas?: number; availableReplicas?: number }
}

export default function Services() {
  const [services, setServices] = useState<Deployment[]>([])
  const [loading, setLoading] = useState(true)

  const fetchServices = () => {
    setLoading(true)
    axios.get('/api/services')
      .then(res => setServices(res.data.data || []))
      .catch(() => Toast.error('获取服务列表失败'))
      .finally(() => setLoading(false))
  }

  useEffect(() => { fetchServices() }, [])

  const handleScale = async (name: string, replicas: number) => {
    try {
      await axios.post(`/api/services/${name}/scale`, { replicas })
      Toast.success(`${name} 已调整为 ${replicas} 副本`)
      fetchServices()
    } catch (e: unknown) {
      Toast.error(`扩缩容失败: ${e instanceof Error ? e.message : '未知错误'}`)
    }
  }

  if (loading) return <Spin size="large" />

  const columns = [
    { title: '服务名', dataIndex: 'metadata.name', key: 'name', render: (_: unknown, r: Deployment) => r.metadata.name },
    { title: '镜像', key: 'image', render: (_: unknown, r: Deployment) => r.spec.template.spec.containers[0]?.image },
    { title: '副本数', key: 'replicas', render: (_: unknown, r: Deployment) => `${r.status?.readyReplicas ?? 0}/${r.spec.replicas}` },
    {
      title: '操作', key: 'action', render: (_: unknown, r: Deployment) => (
        <span>
          <InputNumber
            defaultValue={r.spec.replicas}
            min={0}
            max={10}
            style={{ width: 80, marginRight: 8 }}
            onChange={(v) => handleScale(r.metadata.name, v as number)}
          />
          <Button size="small" onClick={fetchServices}>刷新</Button>
        </span>
      )
    },
  ]

  return (
    <div>
      <h2>服务管理</h2>
      <Table dataSource={services} columns={columns} rowKey={(r) => r?.metadata?.name ?? ''} pagination={false} />
    </div>
  )
}
