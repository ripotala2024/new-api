import { useEffect, useState } from 'react'
import { Card, Row, Col, Descriptions, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface ClusterInfo {
  version: string
  node_count: number
  pod_count: number
  deploy_count: number
  total_cpu: number
  total_memory_gb: number
}

export default function Dashboard() {
  const [info, setInfo] = useState<ClusterInfo | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    axios.get('/api/cluster/info')
      .then(res => setInfo(res.data.data))
      .finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  return (
    <div>
      <h2>集群总览</h2>
      <Row gutter={16} style={{ marginBottom: 16 }}>
        <Col span={6}>
          <Card title="Deployment 数">{info?.deploy_count ?? '-'}</Card>
        </Col>
        <Col span={6}>
          <Card title="Pod 数">{info?.pod_count ?? '-'}</Card>
        </Col>
        <Col span={6}>
          <Card title="节点数">{info?.node_count ?? '-'}</Card>
        </Col>
        <Col span={6}>
          <Card title="CPU 核心">{info?.total_cpu ?? '-'}</Card>
        </Col>
      </Row>
      {info && (
        <Card title="系统信息">
          <Descriptions
            data={[
              { key: 'K8s 版本', value: info.version },
              { key: '节点数', value: String(info.node_count) },
              { key: '内存', value: `${info.total_memory_gb} GB` },
            ]}
          />
        </Card>
      )}
    </div>
  )
}
