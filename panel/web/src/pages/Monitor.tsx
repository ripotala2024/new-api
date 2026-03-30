import { useEffect, useState, useCallback, useRef } from 'react'
import { Card, Table, Tag, Select, Typography, Switch, Row, Col } from '@douyinfe/semi-ui'
import type { TagColor } from '@douyinfe/semi-ui/lib/es/tag/interface'
import { IconBell, IconBellStroked } from '@douyinfe/semi-icons'
import axios from 'axios'
import { useMonitorSSE } from '../hooks/useMonitorSSE'
import type { ClassifiedError } from '../hooks/useMonitorSSE'
import { useInterval } from '../hooks/useInterval'

const LEVEL_CONFIG: Record<number, { color: TagColor; text: string }> = {
  1: { color: 'red', text: '1级' },
  2: { color: 'orange', text: '2级' },
  3: { color: 'grey', text: '3级' },
}

interface Stats {
  level1: number
  level2: number
  level3: number
  [key: string]: number
}

interface DutyStatus {
  config: {
    manual_override: number
    work_start: string
    work_end: string
    work_days: string
    timezone: string
  }
  on_duty: boolean
}

export default function Monitor() {
  const [stats, setStats] = useState<Stats | null>(null)
  const [duty, setDuty] = useState<DutyStatus | null>(null)
  const [levelFilter, setLevelFilter] = useState<number | ''>('')
  const [channelFilter, setChannelFilter] = useState('')
  const [soundEnabled, setSoundEnabled] = useState(true)
  const audioRef = useRef<HTMLAudioElement | null>(null)
  const prevCountRef = useRef(0)

  const { errors, connected } = useMonitorSSE(true)

  const fetchStats = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/stats')
      setStats(res.data.data)
    } catch { /* 静默 */ }
  }, [])

  const fetchDuty = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/duty')
      setDuty(res.data.data)
    } catch { /* 静默 */ }
  }, [])

  useEffect(() => {
    fetchStats()
    fetchDuty()
    audioRef.current = new Audio('/alert.mp3')
  }, [fetchStats, fetchDuty])

  useInterval(() => fetchStats(), 30000)

  // 1 级错误声音 + 浏览器通知
  useEffect(() => {
    if (errors.length === 0 || errors.length <= prevCountRef.current) {
      prevCountRef.current = errors.length
      return
    }
    prevCountRef.current = errors.length
    const latest = errors[0]
    if (latest.level === 1) {
      if (soundEnabled && audioRef.current) {
        audioRef.current.play().catch(() => {})
      }
      if ('Notification' in window && Notification.permission === 'granted') {
        new Notification('1级告警', {
          body: `通道 ${latest.channel_id}: ${latest.error_info.error_code}`,
        })
      }
    }
  }, [errors.length, soundEnabled])

  // 请求通知权限
  useEffect(() => {
    if ('Notification' in window && Notification.permission === 'default') {
      Notification.requestPermission()
    }
  }, [])

  const toggleDuty = async () => {
    if (!duty) return
    const next = duty.config.manual_override === 1 ? 2 : 1
    await axios.post('/api/monitor/duty/override', { manual_override: next })
    fetchDuty()
  }

  const filtered = errors.filter(e => {
    if (levelFilter && e.level !== levelFilter) return false
    if (channelFilter && String(e.channel_id) !== channelFilter) return false
    return true
  })

  const columns = [
    {
      title: '时间',
      dataIndex: 'created_at',
      key: 'time',
      width: 100,
      render: (v: number) => new Date(v * 1000).toLocaleTimeString(),
    },
    {
      title: '级别',
      dataIndex: 'level',
      key: 'level',
      width: 70,
      render: (v: number) => {
        const cfg = LEVEL_CONFIG[v] || LEVEL_CONFIG[3]
        return <Tag color={cfg.color} size="small">{cfg.text}</Tag>
      },
    },
    {
      title: '错误码',
      key: 'error_code',
      width: 200,
      render: (_: unknown, r: ClassifiedError) =>
        <Typography.Text copyable size="small" style={{ fontFamily: 'monospace' }}>
          {r.error_info?.error_code || '-'}
        </Typography.Text>,
    },
    {
      title: '通道ID',
      dataIndex: 'channel_id',
      key: 'channel',
      width: 80,
      render: (v: number) => v || '-',
    },
    {
      title: '模型',
      dataIndex: 'model_name',
      key: 'model',
      width: 150,
    },
    {
      title: '错误摘要',
      dataIndex: 'content',
      key: 'content',
      render: (v: string) =>
        <Typography.Text ellipsis={{ showTooltip: true }} style={{ maxWidth: 400 }}>
          {v}
        </Typography.Text>,
    },
  ]

  const expandedRowRender = (record?: ClassifiedError) => {
    if (!record) return null
    return (
      <div style={{ padding: 12, background: '#f9f9f9', fontFamily: 'monospace', fontSize: 12 }}>
        <p><strong>Request ID:</strong> {record.request_id || '-'}</p>
        <p><strong>用户:</strong> {record.username || '-'} / Token: {record.token_name || '-'}</p>
        <p><strong>错误类型:</strong> {record.error_info?.error_type || '-'}</p>
        <p><strong>状态码:</strong> {record.error_info?.status_code || '-'}</p>
        <p><strong>完整内容:</strong> {record.content}</p>
      </div>
    )
  }

  return (
    <div>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16 }}>
        <h2 style={{ margin: 0 }}>错误监控</h2>
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <Tag color={connected ? 'green' : 'red'} size="small">
            {connected ? '已连接' : '断开'}
          </Tag>
          <Tag
            color={duty?.on_duty ? 'green' : 'grey'}
            size="small"
            style={{ cursor: 'pointer' }}
            onClick={toggleDuty}
          >
            {duty?.on_duty ? '有人值班' : '无人值班'}
          </Tag>
          <Switch
            checked={soundEnabled}
            onChange={setSoundEnabled}
            checkedText={<IconBell />}
            uncheckedText={<IconBellStroked />}
          />
        </div>
      </div>

      {/* 统计卡片 */}
      <Row gutter={16} style={{ marginBottom: 16 }}>
        {[
          { key: 'level1', label: '1级错误', color: '#ff4d4f' },
          { key: 'level2', label: '2级错误', color: '#fa8c16' },
          { key: 'level3', label: '3级错误', color: '#8c8c8c' },
        ].map(item => (
          <Col span={8} key={item.key}>
            <Card style={{ textAlign: 'center' }}>
              <div style={{ fontSize: 28, fontWeight: 'bold', color: item.color }}>
                {stats ? (stats as Record<string, number>)[item.key] ?? 0 : '-'}
              </div>
              <div style={{ color: '#666', marginTop: 4 }}>{item.label}（近1小时）</div>
            </Card>
          </Col>
        ))}
      </Row>

      {/* 筛选栏 */}
      <Card style={{ marginBottom: 16 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
          <Select
            placeholder="级别筛选"
            value={levelFilter}
            onChange={v => setLevelFilter(v as number | '')}
            style={{ width: 120 }}
            showClear
          >
            <Select.Option value={1}>1级</Select.Option>
            <Select.Option value={2}>2级</Select.Option>
            <Select.Option value={3}>3级</Select.Option>
          </Select>
          <Select
            placeholder="通道筛选"
            value={channelFilter}
            onChange={v => setChannelFilter(v as string)}
            style={{ width: 150 }}
            showClear
            filter
          >
            {[...new Set(errors.map(e => e.channel_id))].filter(Boolean).map(id => (
              <Select.Option key={id} value={String(id)}>{`通道 ${id}`}</Select.Option>
            ))}
          </Select>
          <Typography.Text type="tertiary" size="small">
            共 {filtered.length} 条
          </Typography.Text>
        </div>
      </Card>

      {/* 错误列表 */}
      <Card>
        <Table
          dataSource={filtered}
          columns={columns}
          rowKey="id"
          pagination={{ pageSize: 50 }}
          expandedRowRender={expandedRowRender}
          size="small"
        />
      </Card>
    </div>
  )
}
