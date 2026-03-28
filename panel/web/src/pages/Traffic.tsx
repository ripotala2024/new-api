import { Card } from '@douyinfe/semi-ui'

export default function Traffic() {
  return (
    <div>
      <h2>流量监控</h2>
      <Card>
        <iframe
          src="/api/traefik/dashboard/"
          style={{ width: '100%', height: 'calc(100vh - 180px)', border: 'none' }}
          title="Traefik Dashboard"
        />
      </Card>
    </div>
  )
}
