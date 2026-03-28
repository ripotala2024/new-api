import { useEffect, useState } from 'react'
import { Card, Row, Col, Descriptions, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface SwarmInfo {
  swarm: Record<string, unknown>
  containers: number
  images: number
  serverVersion: string
  os: string
  arch: string
  cpus: number
  memory: number
}

export default function Dashboard() {
  const [info, setInfo] = useState<SwarmInfo | null>(null)
  const [services, setServices] = useState<unknown[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    Promise.all([
      axios.get('/api/swarm/info'),
      axios.get('/api/services'),
    ]).then(([infoRes, svcRes]) => {
      setInfo(infoRes.data.data)
      setServices(svcRes.data.data || [])
    }).finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  return (
    <div>
      <h2>集群总览</h2>
      <Row gutter={16} style={{ marginBottom: 16 }}>
        <Col span={6}>
          <Card title="服务数">{services.length}</Card>
        </Col>
        <Col span={6}>
          <Card title="容器数">{info?.containers ?? '-'}</Card>
        </Col>
        <Col span={6}>
          <Card title="镜像数">{info?.images ?? '-'}</Card>
        </Col>
        <Col span={6}>
          <Card title="CPU 核心">{info?.cpus ?? '-'}</Card>
        </Col>
      </Row>
      {info && (
        <Card title="系统信息">
          <Descriptions
            data={[
              { key: 'Docker 版本', value: info.serverVersion },
              { key: '操作系统', value: info.os },
              { key: '架构', value: info.arch },
              { key: '内存', value: `${Math.round((info.memory || 0) / 1024 / 1024 / 1024)} GB` },
            ]}
          />
        </Card>
      )}
    </div>
  )
}
