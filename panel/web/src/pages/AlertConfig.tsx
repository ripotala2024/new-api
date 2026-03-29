import { useEffect, useState, useCallback } from 'react'
import { Card, Table, Button, Modal, Form, Switch, Toast, Typography } from '@douyinfe/semi-ui'
import { IconPlus, IconDelete, IconEdit } from '@douyinfe/semi-icons'
import axios from 'axios'

interface AlertRule {
  id: number
  error_code: string
  error_type: string
  status_code: number
  keyword: string
  level: number
  enabled: number
}

interface DutyConfig {
  config: {
    id: number
    manual_override: number
    work_start: string
    work_end: string
    work_days: string
    timezone: string
  }
  on_duty: boolean
}

interface AlertHistoryItem {
  id: number
  log_id: number
  channel_id: number
  error_code: string
  level: number
  notify_type: string
  status: string
  created_at: string
}

const WEEKDAYS = [
  { label: '周一', value: '1' },
  { label: '周二', value: '2' },
  { label: '周三', value: '3' },
  { label: '周四', value: '4' },
  { label: '周五', value: '5' },
  { label: '周六', value: '6' },
  { label: '周日', value: '7' },
]

export default function AlertConfig() {
  const [rules, setRules] = useState<AlertRule[]>([])
  const [duty, setDuty] = useState<DutyConfig | null>(null)
  const [history, setHistory] = useState<AlertHistoryItem[]>([])
  const [ruleModalVisible, setRuleModalVisible] = useState(false)
  const [editingRule, setEditingRule] = useState<AlertRule | null>(null)
  const [loading, setLoading] = useState(true)

  const fetchRules = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/rules')
      setRules(res.data.data || [])
    } catch { /* silent */ }
  }, [])

  const fetchDuty = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/duty')
      setDuty(res.data.data)
    } catch { /* silent */ }
  }, [])

  const fetchHistory = useCallback(async () => {
    try {
      const res = await axios.get('/api/monitor/alerts')
      setHistory(res.data.data || [])
    } catch { /* silent */ }
  }, [])

  useEffect(() => {
    Promise.all([fetchRules(), fetchDuty(), fetchHistory()]).finally(() => setLoading(false))
  }, [fetchRules, fetchDuty, fetchHistory])

  const handleSaveRule = async (values: Record<string, unknown>) => {
    try {
      if (editingRule) {
        await axios.put(`/api/monitor/rules/${editingRule.id}`, values)
        Toast.success('规则已更新')
      } else {
        await axios.post('/api/monitor/rules', { ...values, enabled: 1 })
        Toast.success('规则已创建')
      }
      setRuleModalVisible(false)
      setEditingRule(null)
      fetchRules()
    } catch {
      Toast.error('操作失败')
    }
  }

  const handleDeleteRule = async (id: number) => {
    Modal.confirm({
      title: '确认删除',
      content: '确定要删除这条告警规则吗？',
      onOk: async () => {
        await axios.delete(`/api/monitor/rules/${id}`)
        Toast.success('已删除')
        fetchRules()
      },
    })
  }

  const handleToggleRule = async (rule: AlertRule) => {
    await axios.put(`/api/monitor/rules/${rule.id}`, {
      ...rule,
      enabled: rule.enabled ? 0 : 1,
    })
    fetchRules()
  }

  const handleSaveDuty = async (values: Record<string, unknown>) => {
    try {
      await axios.put('/api/monitor/duty', values)
      Toast.success('值班配置已更新')
      fetchDuty()
    } catch {
      Toast.error('保存失败')
    }
  }

  const ruleColumns = [
    { title: 'ID', dataIndex: 'id', key: 'id', width: 60 },
    { title: '错误码', dataIndex: 'error_code', key: 'error_code', width: 200 },
    { title: '错误类型', dataIndex: 'error_type', key: 'error_type', width: 150 },
    { title: '状态码', dataIndex: 'status_code', key: 'status_code', width: 80 },
    { title: '关键词', dataIndex: 'keyword', key: 'keyword', width: 150 },
    {
      title: '级别',
      dataIndex: 'level',
      key: 'level',
      width: 60,
      render: (v: number) => <Typography.Text strong>{v}</Typography.Text>,
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      key: 'enabled',
      width: 70,
      render: (_: unknown, r: AlertRule) => (
        <Switch checked={!!r.enabled} onChange={() => handleToggleRule(r)} size="small" />
      ),
    },
    {
      title: '操作',
      key: 'actions',
      width: 120,
      render: (_: unknown, r: AlertRule) => (
        <div style={{ display: 'flex', gap: 8 }}>
          <Button
            icon={<IconEdit />}
            size="small"
            theme="light"
            onClick={() => { setEditingRule(r); setRuleModalVisible(true) }}
          />
          <Button
            icon={<IconDelete />}
            size="small"
            theme="light"
            type="danger"
            onClick={() => handleDeleteRule(r.id)}
          />
        </div>
      ),
    },
  ]

  const historyColumns = [
    { title: '时间', dataIndex: 'created_at', key: 'time', width: 180 },
    { title: '日志ID', dataIndex: 'log_id', key: 'log_id', width: 80 },
    { title: '通道ID', dataIndex: 'channel_id', key: 'channel', width: 80 },
    { title: '错误码', dataIndex: 'error_code', key: 'error_code', width: 200 },
    { title: '级别', dataIndex: 'level', key: 'level', width: 60 },
    { title: '通知方式', dataIndex: 'notify_type', key: 'notify_type', width: 100 },
    { title: '状态', dataIndex: 'status', key: 'status', width: 80 },
  ]

  return (
    <div>
      <h2>告警配置</h2>

      <Card title="值班配置" style={{ marginBottom: 16 }}>
        {duty && (
          <Form
            initValues={{
              work_start: duty.config.work_start,
              work_end: duty.config.work_end,
              work_days: duty.config.work_days.split(','),
              timezone: duty.config.timezone,
            }}
            onSubmit={values => handleSaveDuty({
              ...values,
              work_days: (values.work_days as string[]).join(','),
            })}
            layout="horizontal"
          >
            <Form.Input field="work_start" label="上班时间" style={{ width: 120 }} />
            <Form.Input field="work_end" label="下班时间" style={{ width: 120 }} />
            <Form.CheckboxGroup field="work_days" label="工作日" options={WEEKDAYS} direction="horizontal" />
            <Form.Input field="timezone" label="时区" style={{ width: 200 }} />
            <Button htmlType="submit" theme="solid" style={{ marginTop: 12 }}>保存</Button>
          </Form>
        )}
      </Card>

      <Card
        title="告警规则"
        style={{ marginBottom: 16 }}
        headerExtraContent={
          <Button
            icon={<IconPlus />}
            theme="solid"
            size="small"
            onClick={() => { setEditingRule(null); setRuleModalVisible(true) }}
          >
            新增规则
          </Button>
        }
      >
        <Table dataSource={rules} columns={ruleColumns} rowKey="id" pagination={false} size="small" loading={loading} />
      </Card>

      <Card title="告警发送历史">
        <Table dataSource={history} columns={historyColumns} rowKey="id" pagination={{ pageSize: 20 }} size="small" />
      </Card>

      <Modal
        title={editingRule ? '编辑规则' : '新增规则'}
        visible={ruleModalVisible}
        onCancel={() => { setRuleModalVisible(false); setEditingRule(null) }}
        footer={null}
      >
        <Form
          initValues={editingRule ? { ...editingRule } as Record<string, unknown> : { error_code: '', error_type: '', status_code: 0, keyword: '', level: 3, enabled: 1 }}
          onSubmit={handleSaveRule}
        >
          <Form.Input field="error_code" label="错误码" placeholder="如 invalid_api_key" />
          <Form.Input field="error_type" label="错误类型" placeholder="如 authentication_error" />
          <Form.InputNumber field="status_code" label="HTTP 状态码" placeholder="如 504" />
          <Form.Input field="keyword" label="关键词" placeholder="内容匹配关键词" />
          <Form.Select field="level" label="级别">
            <Form.Select.Option value={1}>1级（紧急）</Form.Select.Option>
            <Form.Select.Option value={2}>2级（需关注）</Form.Select.Option>
            <Form.Select.Option value={3}>3级（低优先级）</Form.Select.Option>
          </Form.Select>
          <Button htmlType="submit" theme="solid" block style={{ marginTop: 16 }}>
            {editingRule ? '更新' : '创建'}
          </Button>
        </Form>
      </Modal>
    </div>
  )
}
