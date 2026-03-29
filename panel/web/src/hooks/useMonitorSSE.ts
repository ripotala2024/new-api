import { useEffect, useRef, useCallback, useState } from 'react'

export interface ClassifiedError {
  id: number
  created_at: number
  content: string
  channel_id: number
  channel_name: string
  model_name: string
  token_name: string
  username: string
  group: string
  request_id: string
  level: number
  error_info: {
    error_code: string
    error_type: string
    status_code: number
    channel_id: number
  }
}

export function useMonitorSSE(enabled: boolean) {
  const [errors, setErrors] = useState<ClassifiedError[]>([])
  const [connected, setConnected] = useState(false)
  const esRef = useRef<EventSource | null>(null)

  const connect = useCallback(() => {
    if (esRef.current) esRef.current.close()

    const es = new EventSource('/api/monitor/sse')
    esRef.current = es

    es.onopen = () => setConnected(true)

    es.onmessage = (e) => {
      try {
        const err: ClassifiedError = JSON.parse(e.data)
        setErrors(prev => [err, ...prev].slice(0, 500))
      } catch {
        // 忽略解析失败
      }
    }

    es.onerror = () => {
      setConnected(false)
      es.close()
      setTimeout(() => {
        if (enabled) connect()
      }, 3000)
    }
  }, [enabled])

  useEffect(() => {
    if (enabled) {
      connect()
    }
    return () => {
      esRef.current?.close()
      esRef.current = null
    }
  }, [enabled, connect])

  const clearErrors = useCallback(() => setErrors([]), [])

  return { errors, connected, clearErrors }
}
