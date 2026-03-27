import { useEffect, useState } from 'react'
import { Card, Descriptions, Table, Spin } from '@douyinfe/semi-ui'
import axios from 'axios'

interface ConfigData {
  stack_name: string
  traefik_api: string
  cos_bucket: string
  domain: string
  panel_version: string
}

interface ImageSummary {
  ID: string
  RepoTags: string[]
  Size: number
  Created: number
}

export default function Config() {
  const [config, setConfig] = useState<ConfigData | null>(null)
  const [images, setImages] = useState<ImageSummary[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    Promise.all([
      axios.get('/api/config'),
      axios.get('/api/images'),
    ]).then(([cfgRes, imgRes]) => {
      setConfig(cfgRes.data.data)
      setImages(imgRes.data.data || [])
    }).finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  const imgColumns = [
    { title: '标签', key: 'tags', render: (_: unknown, r: ImageSummary) => (r.RepoTags || []).join(', ') || '<none>' },
    { title: '大小', key: 'size', render: (_: unknown, r: ImageSummary) => `${Math.round(r.Size / 1024 / 1024)} MB` },
    { title: '创建时间', key: 'created', render: (_: unknown, r: ImageSummary) => new Date(r.Created * 1000).toLocaleString() },
  ]

  return (
    <div>
      <h2>配置管理</h2>
      {config && (
        <Card title="当前配置" style={{ marginBottom: 16 }}>
          <Descriptions data={[
            { key: 'Stack 名称', value: config.stack_name },
            { key: '域名', value: config.domain || '未设置' },
            { key: 'Traefik API', value: config.traefik_api || '默认' },
            { key: 'COS Bucket', value: config.cos_bucket || '默认' },
            { key: '面板版本', value: config.panel_version || '未知' },
          ]} />
        </Card>
      )}
      <Card title="本地镜像">
        <Table dataSource={images} columns={imgColumns} rowKey="ID" pagination={false} />
      </Card>
    </div>
  )
}
