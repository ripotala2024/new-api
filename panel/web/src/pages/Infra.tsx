import { useEffect, useState } from 'react'
import { Table, Card, Descriptions, Spin, Button } from '@douyinfe/semi-ui'
import axios from 'axios'

interface K8sNode {
  metadata: { name: string; uid: string }
  status: {
    addresses: { type: string; address: string }[]
    nodeInfo: {
      osImage: string
      architecture: string
      kubeletVersion: string
      operatingSystem: string
      containerRuntimeVersion: string
    }
    capacity: { cpu: string; memory: string }
  }
}

interface ClusterInfo {
  version: string
  node_count: number
  pod_count: number
  deploy_count: number
  total_cpu: number
  total_memory_gb: number
}

export default function Infra() {
  const [nodes, setNodes] = useState<K8sNode[]>([])
  const [info, setInfo] = useState<ClusterInfo | null>(null)
  const [loading, setLoading] = useState(true)
  const [kuboardUrl, setKuboardUrl] = useState('')

  useEffect(() => {
    Promise.all([
      axios.get('/api/nodes'),
      axios.get('/api/cluster/info'),
      axios.get('/api/config'),
    ]).then(([nodesRes, infoRes, configRes]) => {
      setNodes(nodesRes.data.data || [])
      setInfo(infoRes.data.data)
      setKuboardUrl(configRes.data.data?.kuboard_url || '')
    }).finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  const getAddr = (n: K8sNode, type: string) =>
    n.status.addresses?.find(a => a.type === type)?.address || '-'

  const columns = [
    { title: '节点名', dataIndex: 'metadata.name', key: 'name', render: (_: unknown, r: K8sNode) => r.metadata.name },
    { title: '状态', key: 'os', render: (_: unknown, r: K8sNode) => r.status.nodeInfo.osImage },
    { title: 'IP', key: 'ip', render: (_: unknown, r: K8sNode) => getAddr(r, 'InternalIP') },
    { title: '架构', key: 'arch', render: (_: unknown, r: K8sNode) => r.status.nodeInfo.architecture },
    { title: 'CPU', key: 'cpu', render: (_: unknown, r: K8sNode) => `${r.status.capacity.cpu} 核` },
    { title: '内存', key: 'mem', render: (_: unknown, r: K8sNode) => {
      const ki = parseInt(r.status.capacity.memory) || 0
      return `${Math.round(ki / 1024 / 1024)} GB`
    }},
    { title: '容器运行时', key: 'runtime', render: (_: unknown, r: K8sNode) => r.status.nodeInfo.containerRuntimeVersion },
  ]

  return (
    <div>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 16 }}>
        <h2 style={{ margin: 0 }}>基础设施</h2>
        {kuboardUrl && (
          <Button theme="light" onClick={() => window.open(kuboardUrl, '_blank')}>
            打开 Kuboard
          </Button>
        )}
      </div>
      {info && (
        <Card title="集群信息" style={{ marginBottom: 16 }}>
          <Descriptions data={[
            { key: 'K8s 版本', value: info.version },
            { key: '节点数', value: String(info.node_count) },
            { key: 'Pod 数', value: String(info.pod_count) },
            { key: 'Deployment 数', value: String(info.deploy_count) },
            { key: '总 CPU', value: `${info.total_cpu} 核` },
            { key: '总内存', value: `${info.total_memory_gb} GB` },
          ]} />
        </Card>
      )}
      <Table dataSource={nodes} columns={columns} rowKey="metadata.uid" pagination={false} />
    </div>
  )
}
