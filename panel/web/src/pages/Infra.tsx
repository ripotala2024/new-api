import { useEffect, useState } from 'react'
import { Table, Card, Descriptions, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Node {
  ID: string
  Description: {
    Hostname: string
    Platform: { Architecture: string; OS: string }
    Resources: { NanoCPUs: number; MemoryBytes: number }
  }
  Status: { State: string; Addr: string }
  Spec: { Role: string; Availability: string }
}

interface SwarmInfo {
  serverVersion: string
  os: string
  arch: string
  cpus: number
  memory: number
}

export default function Infra() {
  const [nodes, setNodes] = useState<Node[]>([])
  const [info, setInfo] = useState<SwarmInfo | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    Promise.all([
      axios.get('/api/nodes'),
      axios.get('/api/swarm/info'),
    ]).then(([nodesRes, infoRes]) => {
      setNodes(nodesRes.data.data || [])
      setInfo(infoRes.data.data)
    }).finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  const columns = [
    { title: '主机名', key: 'hostname', render: (_: unknown, r: Node) => r.Description.Hostname },
    { title: '角色', key: 'role', render: (_: unknown, r: Node) => r.Spec.Role },
    { title: '状态', key: 'state', render: (_: unknown, r: Node) => r.Status.State },
    { title: '可用性', key: 'avail', render: (_: unknown, r: Node) => r.Spec.Availability },
    { title: 'IP', key: 'addr', render: (_: unknown, r: Node) => r.Status.Addr },
    { title: 'CPU', key: 'cpu', render: (_: unknown, r: Node) => `${r.Description.Resources.NanoCPUs / 1e9} 核` },
    { title: '内存', key: 'mem', render: (_: unknown, r: Node) => `${Math.round(r.Description.Resources.MemoryBytes / 1024 / 1024 / 1024)} GB` },
  ]

  return (
    <div>
      <h2>基础设施</h2>
      {info && (
        <Card title="集群信息" style={{ marginBottom: 16 }}>
          <Descriptions data={[
            { key: 'Docker', value: info.serverVersion },
            { key: 'OS', value: info.os },
            { key: '架构', value: info.arch },
          ]} />
        </Card>
      )}
      <Table dataSource={nodes} columns={columns} rowKey="ID" pagination={false} />
    </div>
  )
}
