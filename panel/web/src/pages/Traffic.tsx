import { useEffect, useState } from 'react'
import { Table, Card, Spin, Tag } from '@douyinfe/semi-ui'
import axios from 'axios'

interface K8sService {
  metadata: { name: string; namespace: string; uid: string; creationTimestamp: string }
  spec: {
    type: string
    clusterIP: string
    ports: { port: number; targetPort: number; nodePort?: number; protocol: string }[]
    selector: Record<string, string>
  }
}

export default function Traffic() {
  const [services, setServices] = useState<K8sService[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    axios.get('/api/traffic/services').then(res => {
      setServices(res.data.data || [])
    }).catch(() => {}).finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  const columns = [
    { title: '名称', key: 'name', render: (_: unknown, r: K8sService) => r.metadata.name },
    { title: '类型', key: 'type', render: (_: unknown, r: K8sService) => (
      <Tag color={r.spec.type === 'NodePort' ? 'blue' : 'grey'}>{r.spec.type}</Tag>
    )},
    { title: 'Cluster IP', key: 'clusterIP', render: (_: unknown, r: K8sService) => r.spec.clusterIP || '-' },
    { title: '端口', key: 'ports', render: (_: unknown, r: K8sService) =>
      (r.spec.ports || []).map(p =>
        p.nodePort ? `${p.port}:${p.nodePort}/${p.protocol}` : `${p.port}/${p.protocol}`
      ).join(', ')
    },
    { title: '选择器', key: 'selector', render: (_: unknown, r: K8sService) =>
      Object.entries(r.spec.selector || {}).map(([k, v]) => `${k}=${v}`).join(', ') || '-'
    },
    { title: '创建时间', key: 'created', render: (_: unknown, r: K8sService) =>
      new Date(r.metadata.creationTimestamp).toLocaleString()
    },
  ]

  return (
    <div>
      <h2>流量监控</h2>
      <Card>
        <Table dataSource={services} columns={columns} rowKey="metadata.uid" pagination={false} />
      </Card>
    </div>
  )
}
