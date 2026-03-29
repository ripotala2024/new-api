import { useEffect, useState, useCallback } from 'react'
import { Table, Card, Spin, Tag, Select, Button, Typography } from '@douyinfe/semi-ui'
import { IconRefresh } from '@douyinfe/semi-icons'
import axios from 'axios'
import { useInterval } from '../hooks/useInterval'

interface PortInfo {
  port: number
  targetPort: number
  nodePort?: number
  protocol: string
}

interface PodNetStats {
  name: string
  status: string
  connections: number
  rxBytes: number
  txBytes: number
  error?: string
}

interface ServiceStats {
  name: string
  type: string
  clusterIP: string
  ports: PortInfo[]
  totalConnections: number
  totalRxBytes: number
  totalTxBytes: number
  pods: PodNetStats[]
}

interface TrafficStatsResponse {
  services: ServiceStats[]
  timestamp: string
}

const INTERVAL_OPTIONS = [
  { label: '5 秒', value: 5000 },
  { label: '10 秒', value: 10000 },
  { label: '30 秒', value: 30000 },
  { label: '关闭', value: 0 },
]

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(1024))
  const val = bytes / Math.pow(1024, i)
  return `${val.toFixed(i > 0 ? 1 : 0)} ${units[i]}`
}

export default function Traffic() {
  const [data, setData] = useState<TrafficStatsResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [interval, setIntervalVal] = useState<number>(10000)

  const fetchStats = useCallback(async (showRefreshing = false) => {
    if (showRefreshing) setRefreshing(true)
    try {
      const res = await axios.get('/api/traffic/stats')
      setData(res.data.data)
    } catch {
      // 静默处理，保留上次数据
    } finally {
      setLoading(false)
      setRefreshing(false)
    }
  }, [])

  useEffect(() => { fetchStats() }, [fetchStats])

  useInterval(() => fetchStats(), interval || null)

  const podColumns = [
    {
      title: 'Pod',
      dataIndex: 'name',
      key: 'name',
      render: (name: string) => (
        <Typography.Text size="small" style={{ fontFamily: 'monospace' }}>{name}</Typography.Text>
      ),
    },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      width: 90,
      render: (status: string) => (
        <Tag color={status === 'Running' ? 'green' : 'orange'} size="small">{status}</Tag>
      ),
    },
    {
      title: '连接数',
      dataIndex: 'connections',
      key: 'connections',
      width: 90,
      align: 'right' as const,
    },
    {
      title: '入流量',
      dataIndex: 'rxBytes',
      key: 'rxBytes',
      width: 110,
      align: 'right' as const,
      render: (v: number) => formatBytes(v),
    },
    {
      title: '出流量',
      dataIndex: 'txBytes',
      key: 'txBytes',
      width: 110,
      align: 'right' as const,
      render: (v: number) => formatBytes(v),
    },
    {
      title: '',
      dataIndex: 'error',
      key: 'error',
      render: (err: string | undefined) =>
        err ? <Typography.Text type="danger" size="small">{err}</Typography.Text> : null,
    },
  ]

  const expandedRowRender = (record?: ServiceStats) => {
    if (!record?.pods || record.pods.length === 0) {
      return <Typography.Text type="tertiary">无关联 Pod</Typography.Text>
    }
    return (
      <Table
        dataSource={record.pods}
        columns={podColumns}
        rowKey="name"
        pagination={false}
        size="small"
      />
    )
  }

  const serviceColumns = [
    {
      title: '服务名称',
      dataIndex: 'name',
      key: 'name',
    },
    {
      title: '类型',
      dataIndex: 'type',
      key: 'type',
      width: 110,
      render: (type: string) => (
        <Tag color={type === 'NodePort' ? 'blue' : 'grey'}>{type}</Tag>
      ),
    },
    {
      title: 'Cluster IP',
      dataIndex: 'clusterIP',
      key: 'clusterIP',
      width: 140,
      render: (ip: string) => ip || '-',
    },
    {
      title: '端口',
      dataIndex: 'ports',
      key: 'ports',
      render: (ports: PortInfo[]) =>
        (ports || []).map(p =>
          p.nodePort ? `${p.port}:${p.nodePort}/${p.protocol}` : `${p.port}/${p.protocol}`
        ).join(', '),
    },
    {
      title: '总连接',
      dataIndex: 'totalConnections',
      key: 'totalConnections',
      width: 90,
      align: 'right' as const,
    },
    {
      title: '总入流量',
      dataIndex: 'totalRxBytes',
      key: 'totalRxBytes',
      width: 110,
      align: 'right' as const,
      render: (v: number) => formatBytes(v),
    },
    {
      title: '总出流量',
      dataIndex: 'totalTxBytes',
      key: 'totalTxBytes',
      width: 110,
      align: 'right' as const,
      render: (v: number) => formatBytes(v),
    },
  ]

  if (loading) return <Spin size="large" />

  return (
    <div>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16 }}>
        <h2 style={{ margin: 0 }}>流量监控</h2>
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          {data?.timestamp && (
            <Typography.Text type="tertiary" size="small">
              更新于 {new Date(data.timestamp).toLocaleTimeString()}
            </Typography.Text>
          )}
          <Select
            value={interval}
            onChange={v => setIntervalVal(v as number)}
            style={{ width: 100 }}
            size="small"
            optionList={INTERVAL_OPTIONS}
          />
          <Button
            icon={<IconRefresh spin={refreshing} />}
            size="small"
            onClick={() => fetchStats(true)}
            loading={refreshing}
          >
            刷新
          </Button>
        </div>
      </div>
      <Card>
        <Table
          dataSource={data?.services || []}
          columns={serviceColumns}
          rowKey="name"
          pagination={false}
          expandedRowRender={expandedRowRender}
        />
      </Card>
    </div>
  )
}
