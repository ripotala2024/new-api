import { useEffect, useState, useRef } from 'react'
import { Select, Button, Card, Switch } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Deployment {
  metadata: { name: string }
}

// 将 ISO 时间戳缩短为 HH:mm:ss 格式，去除重复的纳秒精度和日期部分
const ISO_TS_RE = /^\d{4}-\d{2}-\d{2}T(\d{2}:\d{2}:\d{2})\.\d+Z/

function formatLogLine(line: string): string {
  const match = line.match(ISO_TS_RE)
  if (!match) return line
  return line.replace(ISO_TS_RE, match[1])
}

export default function Logs() {
  const [services, setServices] = useState<string[]>([])
  const [selected, setSelected] = useState('')
  const [logs, setLogs] = useState('')
  const [follow, setFollow] = useState(true)
  const logRef = useRef<HTMLPreElement>(null)
  const eventSourceRef = useRef<EventSource | null>(null)

  useEffect(() => {
    axios.get('/api/services').then(res => {
      const names = (res.data.data || []).map((d: Deployment) => d.metadata.name)
      setServices(names)
      if (names.length > 0) setSelected(names[0])
    })
    return () => { eventSourceRef.current?.close() }
  }, [])

  const fetchLogs = () => {
    if (!selected) return
    if (follow) {
      eventSourceRef.current?.close()
      const es = new EventSource(`/api/logs/${selected}?follow=true&tail=100`)
      es.onmessage = (e) => {
        setLogs(prev => prev + formatLogLine(e.data) + '\n')
        if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight
      }
      eventSourceRef.current = es
    } else {
      eventSourceRef.current?.close()
      axios.get(`/api/logs/${selected}?tail=200`).then(res => {
        const raw = res.data.data || ''
        const formatted = raw.split('\n').map(formatLogLine).join('\n')
        setLogs(formatted)
      })
    }
  }

  useEffect(() => { if (selected) fetchLogs() }, [selected, follow])

  return (
    <div>
      <h2>日志查看</h2>
      <Card style={{ marginBottom: 16 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 16, flexWrap: 'nowrap' }}>
          <Select value={selected} onChange={v => setSelected(v as string)} style={{ width: 200 }}>
            {services.map(s => <Select.Option key={s} value={s}>{s}</Select.Option>)}
          </Select>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, whiteSpace: 'nowrap' }}>
            <span style={{ fontSize: 14, color: follow ? '#0077fa' : '#86909c' }}>{follow ? '动态' : '静态'}</span>
            <Switch checked={follow} onChange={setFollow} />
          </div>
          <Button onClick={fetchLogs}>刷新</Button>
        </div>
      </Card>
      <pre
        ref={logRef}
        style={{
          background: '#1e1e1e', color: '#d4d4d4', padding: 16,
          borderRadius: 4, height: 'calc(100vh - 250px)', overflow: 'auto',
          fontSize: 12, lineHeight: 1.5,
        }}
      >
        {logs || '暂无日志'}
      </pre>
    </div>
  )
}
