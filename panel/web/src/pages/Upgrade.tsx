import { useEffect, useState } from 'react'
import { Card, Button, Table, Toast, Spin, Tag } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Version {
  version: string
  file: string
  date: string
}

interface Manifest {
  latest: string
  file: string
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

  const handleDownloadAndUpgrade = async (file: string, version: string) => {
    setUpgrading(true)
    try {
      const form = new FormData()
      form.append('file', file)
      await axios.post('/api/versions/download', form)
      Toast.success('镜像下载完成')

      const upgradeForm = new FormData()
      upgradeForm.append('image', `new-api:${version}`)
      await axios.post('/api/upgrade', upgradeForm)
      Toast.success(`升级到 ${version} 已触发`)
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
    { title: '版本', dataIndex: 'version', key: 'version', render: (v: string) => (
      <span>{v} {manifest?.latest === v && <Tag color="green">最新</Tag>}</span>
    )},
    { title: '文件', dataIndex: 'file', key: 'file' },
    { title: '日期', dataIndex: 'date', key: 'date' },
    { title: '操作', key: 'action', render: (_: unknown, r: Version) => (
      <Button size="small" loading={upgrading} onClick={() => handleDownloadAndUpgrade(r.file, r.version)}>
        升级到此版本
      </Button>
    )},
  ]

  return (
    <div>
      <h2>升级管理</h2>
      <Card style={{ marginBottom: 16 }}>
        <p>当前最新版本: <strong>{manifest?.latest ?? '未知'}</strong></p>
        <Button type="warning" onClick={handleRollback}>回滚到上一版本</Button>
      </Card>
      <Table dataSource={manifest?.versions || []} columns={columns} rowKey="version" pagination={false} />
    </div>
  )
}
