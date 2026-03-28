import { useEffect, useState } from 'react'
import { Table, Button, InputNumber, Toast, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Service {
  ID: string
  Spec: {
    Name: string
    Mode: { Replicated?: { Replicas: number } }
    TaskTemplate: { ContainerSpec: { Image: string } }
  }
}

export default function Services() {
  const [services, setServices] = useState<Service[]>([])
  const [loading, setLoading] = useState(true)

  const fetchServices = () => {
    setLoading(true)
    axios.get('/api/services')
      .then(res => setServices(res.data.data || []))
      .finally(() => setLoading(false))
  }

  useEffect(() => { fetchServices() }, [])

  const handleScale = async (name: string, replicas: number) => {
    const shortName = name.replace('new-api_', '')
    const form = new FormData()
    form.append('replicas', String(replicas))
    try {
      await axios.post(`/api/services/${shortName}/scale`, form)
      Toast.success(`${shortName} 已调整为 ${replicas} 副本`)
      fetchServices()
    } catch (e: unknown) {
      Toast.error(`扩缩容失败: ${e instanceof Error ? e.message : '未知错误'}`)
    }
  }

  if (loading) return <Spin size="large" />

  const columns = [
    { title: '服务名', dataIndex: 'Spec.Name', key: 'name', render: (_: unknown, r: Service) => r.Spec.Name },
    { title: '镜像', key: 'image', render: (_: unknown, r: Service) => r.Spec.TaskTemplate.ContainerSpec.Image },
    { title: '副本数', key: 'replicas', render: (_: unknown, r: Service) => r.Spec.Mode.Replicated?.Replicas ?? 'global' },
    {
      title: '操作', key: 'action', render: (_: unknown, r: Service) => {
        const current = r.Spec.Mode.Replicated?.Replicas ?? 0
        return (
          <span>
            <InputNumber
              defaultValue={current}
              min={0}
              max={10}
              style={{ width: 80, marginRight: 8 }}
              onChange={(v) => handleScale(r.Spec.Name, v as number)}
            />
            <Button size="small" onClick={fetchServices}>刷新</Button>
          </span>
        )
      }
    },
  ]

  return (
    <div>
      <h2>服务管理</h2>
      <Table dataSource={services} columns={columns} rowKey="ID" pagination={false} />
    </div>
  )
}
