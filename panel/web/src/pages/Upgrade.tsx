import { useEffect, useState } from 'react'
import { Card, Button, Table, Toast, Spin, Tag } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Version {
  version: string
  image: string
  date: string
  revision: string
  active: boolean
}

interface Manifest {
  latest: string
  versions: Version[]
}

export default function Upgrade() {
  const [manifest, setManifest] = useState<Manifest | null>(null)
  const [loading, setLoading] = useState(true)
  const [upgrading, setUpgrading] = useState(false)

  useEffect(() => {
    axios.get('/api/versions')
      .then(res => setManifest(res.data.data))
      .catch(() => Toast.error('获取版本列表失败'))
      .finally(() => setLoading(false))
  }, [])

  const handleUpgrade = async (image: string) => {
    setUpgrading(true)
    try {
      await axios.post('/api/upgrade', { image })
      Toast.success(`升级到 ${image} 已触发`)
    } catch {
      Toast.error('升级失败')
    } finally {
      setUpgrading(false)
    }
  }

  const handleRollback = async () => {
    try {
      await axios.post('/api/rollback')
      Toast.success('回滚已触发')
    } catch {
      Toast.error('回滚失败')
    }
  }

  if (loading) return <Spin size="large" />

  const columns = [
    { title: 'Revision', dataIndex: 'revision', key: 'revision' },
    { title: '镜像', dataIndex: 'image', key: 'image', render: (v: string, r: Version) => (
      <span>{v} {r.active && <Tag color="green">当前</Tag>}</span>
    )},
    { title: '创建时间', dataIndex: 'date', key: 'date' },
    { title: '操作', key: 'action', render: (_: unknown, r: Version) => (
      r.active ? null : (
        <Button size="small" loading={upgrading} onClick={() => handleUpgrade(r.image)}>
          切换到此版本
        </Button>
      )
    )},
  ]

  return (
    <div>
      <h2>升级管理</h2>
      <Card style={{ marginBottom: 16 }}>
        <p>当前镜像: <strong>{manifest?.latest ?? '未知'}</strong></p>
        <Button type="warning" onClick={handleRollback}>回滚到上一版本</Button>
      </Card>
      <Table dataSource={manifest?.versions || []} columns={columns} rowKey="revision" pagination={false} />
    </div>
  )
}
