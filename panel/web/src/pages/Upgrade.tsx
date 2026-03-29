import { useEffect, useState, useCallback } from 'react'
import { Card, Button, Table, Toast, Spin, Tag, Tabs, TabPane, Modal } from '@douyinfe/semi-ui'
import axios from 'axios'

interface TagInfo {
  tag: string
  created: string
  platform: string
}

interface CurrentVersions {
  [key: string]: string
}

const IMAGE_TABS = [
  { key: 'new-api', label: 'New API' },
  { key: 'new-api-panel', label: 'Panel' },
  { key: 'new-api-docs', label: 'Docs' },
]

function ImageTab({ image, currentImage, nodeArch }: { image: string; currentImage: string; nodeArch: string }) {
  const [tags, setTags] = useState<TagInfo[]>([])
  const [loading, setLoading] = useState(true)
  const [upgrading, setUpgrading] = useState(false)
  const [restarting, setRestarting] = useState(false)

  const fetchTags = useCallback(() => {
    setLoading(true)
    axios.get('/api/registry/tags', { params: { image } })
      .then(res => setTags(res.data.data?.tags || []))
      .catch(() => Toast.error(`获取 ${image} 版本列表失败`))
      .finally(() => setLoading(false))
  }, [image])

  useEffect(() => { fetchTags() }, [fetchTags])

  const handleUpgrade = (tag: string) => {
    Modal.confirm({
      title: '确认升级',
      content: `确定将 ${image} 升级到 ${tag}？`,
      onOk: async () => {
        setUpgrading(true)
        try {
          await axios.post('/api/registry/upgrade', { image, tag })
          Toast.success(`${image} 升级到 ${tag} 已触发`)
        } catch {
          Toast.error('升级失败')
        } finally {
          setUpgrading(false)
        }
      },
    })
  }

  const handleRestart = () => {
    Modal.confirm({
      title: '确认重启',
      content: `确定重启 ${image}？`,
      onOk: async () => {
        setRestarting(true)
        try {
          await axios.post('/api/registry/restart', { image })
          Toast.success(`${image} 重启已触发`)
        } catch {
          Toast.error('重启失败')
        } finally {
          setRestarting(false)
        }
      },
    })
  }

  // 从完整镜像路径中提取 tag
  const currentTag = currentImage?.split(':').pop() || ''

  const isCompatible = (platform: string) =>
    platform === 'multi' || !nodeArch || platform === nodeArch

  const columns = [
    {
      title: '版本',
      dataIndex: 'tag',
      key: 'tag',
      render: (tag: string) => (
        <span>
          {tag} {tag === currentTag && <Tag color="green">当前</Tag>}
        </span>
      ),
    },
    {
      title: '平台',
      dataIndex: 'platform',
      key: 'platform',
      render: (platform: string) => (
        <Tag color={isCompatible(platform) ? 'blue' : 'red'}>
          {platform}
        </Tag>
      ),
    },
    { title: '日期', dataIndex: 'created', key: 'created' },
    {
      title: '操作',
      key: 'action',
      render: (_: unknown, record: TagInfo) => {
        if (record.tag === currentTag) return null
        const compat = isCompatible(record.platform)
        return (
          <Button
            size="small"
            loading={upgrading}
            disabled={!compat}
            onClick={() => handleUpgrade(record.tag)}
          >
            {compat ? '升级到此版本' : '平台不兼容'}
          </Button>
        )
      },
    },
  ]

  if (loading) return <Spin size="large" />

  return (
    <div>
      <div style={{ marginBottom: 12, display: 'flex', justifyContent: 'flex-end' }}>
        <Button loading={restarting} onClick={handleRestart}>
          重启服务
        </Button>
      </div>
      <Table
        dataSource={tags}
        columns={columns}
        rowKey="tag"
        pagination={{ pageSize: 20 }}
      />
    </div>
  )
}

export default function Upgrade() {
  const [currentVersions, setCurrentVersions] = useState<CurrentVersions>({})
  const [nodeArch, setNodeArch] = useState('')
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    Promise.all([
      axios.get('/api/registry/current'),
      axios.get('/api/registry/platform'),
    ])
      .then(([versionsRes, platformRes]) => {
        setCurrentVersions(versionsRes.data.data || {})
        setNodeArch(platformRes.data.data?.arch || '')
      })
      .catch(() => Toast.error('获取版本信息失败'))
      .finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  return (
    <div>
      <h2>升级管理</h2>
      <Card style={{ marginBottom: 16 }}>
        <Tabs type="line">
          {IMAGE_TABS.map(tab => (
            <TabPane
              tab={`${tab.label} (${currentVersions[tab.key]?.split(':').pop() || '未知'})`}
              itemKey={tab.key}
              key={tab.key}
            >
              <ImageTab
                image={tab.key}
                currentImage={currentVersions[tab.key] || ''}
                nodeArch={nodeArch}
              />
            </TabPane>
          ))}
        </Tabs>
      </Card>
    </div>
  )
}