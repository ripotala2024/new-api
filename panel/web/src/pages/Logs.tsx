import { useEffect, useState, useRef } from 'react'
import { Select, Button, Card, Switch } from '@douyinfe/semi-ui'
import axios from 'axios'

interface Deployment {
  metadata: { name: string }
}

export default function Logs() {
  const [services, setServices] = useState<string[]>([])
  const [selected, setSelected] = useState('')
  const [logs, setLogs] = useState('')
  const [follow, setFollow] = useState(false)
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
        setLogs(prev => prev + e.data + '\n')
        if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight
      }
      eventSourceRef.current = es
    } else {
      eventSourceRef.current?.close()
      axios.get(`/api/logs/${selected}?tail=200`).then(res => {
        setLogs(res.data.data || '')
      })
    }
  }

  useEffect(() => { if (selected) fetchLogs() }, [selected, follow])

  return (
    <div>
      <h2>日志查看</h2>
      <Card style={{ marginBottom: 16 }}>
        <span style={{ marginRight: 16 }}>
          <Select value={selected} onChange={v => setSelected(v as string)} style={{ width: 200 }}>
            {services.map(s => <Select.Option key={s} value={s}>{s}</Select.Option>)}
          </Select>
        </span>
        <Switch checked={follow} onChange={setFollow} checkedText="实时" uncheckedText="静态" />
        <Button style={{ marginLeft: 16 }} onClick={fetchLogs}>刷新</Button>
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
