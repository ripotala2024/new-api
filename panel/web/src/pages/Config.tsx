import { useEffect, useState } from 'react'
import { Card, Descriptions, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface ConfigData {
  namespace: string
  orchestrator: string
  traefik_api: string
  cos_bucket: string
  domain: string
  panel_version: string
}

export default function Config() {
  const [config, setConfig] = useState<ConfigData | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    axios.get('/api/config').then(res => {
      setConfig(res.data.data)
    }).finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  return (
    <div>
      <h2>配置管理</h2>
      {config && (
        <Card title="当前配置">
          <Descriptions data={[
            { key: '命名空间', value: config.namespace || '-' },
            { key: '编排器', value: config.orchestrator || '-' },
            { key: '域名', value: config.domain || '未设置' },
            { key: 'Traefik API', value: config.traefik_api || '默认' },
            { key: 'COS Bucket', value: config.cos_bucket || '默认' },
            { key: '面板版本', value: config.panel_version || '未知' },
          ]} />
        </Card>
      )}
    </div>
  )
}
