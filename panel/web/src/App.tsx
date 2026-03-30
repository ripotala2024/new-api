import { BrowserRouter, Routes, Route, Navigate, useNavigate } from 'react-router-dom'
import { Layout, Nav, Button } from '@douyinfe/semi-ui'
import { IconDesktop, IconServer, IconUpload, IconFile, IconPulse, IconExit, IconAlertTriangle } from '@douyinfe/semi-icons'
import Dashboard from './pages/Dashboard'
import Services from './pages/Services'
import Upgrade from './pages/Upgrade'
import Logs from './pages/Logs'
import Traffic from './pages/Traffic'
import Infra from './pages/Infra'
import Monitor from './pages/Monitor'
import AlertConfig from './pages/AlertConfig'
import Login from './pages/Login'
import { useAuth, AuthProvider } from './hooks/useAuth'

const { Sider, Content } = Layout

function AppLayout() {
  const navigate = useNavigate()
  const { logout } = useAuth()

  const handleLogout = () => {
    logout()
    navigate('/login')
  }

  return (
    <Layout style={{ height: '100vh' }}>
      <Sider>
        <Nav
          items={[
            { itemKey: '/', text: '面板总览', icon: <IconDesktop /> },
            { itemKey: '/services', text: '服务管理', icon: <IconServer /> },
            { itemKey: '/upgrade', text: '升级管理', icon: <IconUpload /> },
            { itemKey: '/logs', text: '查看日志', icon: <IconFile /> },
            { itemKey: '/traffic', text: '流量监控', icon: <IconPulse /> },
            { itemKey: '/infra', text: '基础设施', icon: <IconServer /> },
            {
              itemKey: '/monitor',
              text: '错误监控',
              icon: <IconAlertTriangle />,
              items: [
                { itemKey: '/monitor', text: '监控大盘' },
                { itemKey: '/monitor/config', text: '告警配置' },
              ],
            },
          ]}
          onSelect={({ itemKey }) => navigate(itemKey as string)}
          header={{ text: 'New API Panel' }}
          footer={{
            children: (
              <Button icon={<IconExit />} theme="light" type="tertiary" block onClick={handleLogout}>
                登出
              </Button>
            ),
          }}
        />
      </Sider>
      <Content style={{ padding: 24, overflow: 'auto' }}>
        <div style={{ maxWidth: '100%', width: '100%' }}>
          <Routes>
            <Route path="/" element={<Dashboard />} />
            <Route path="/services" element={<Services />} />
            <Route path="/upgrade" element={<Upgrade />} />
            <Route path="/logs" element={<Logs />} />
            <Route path="/traffic" element={<Traffic />} />
            <Route path="/infra" element={<Infra />} />
            <Route path="/monitor" element={<Monitor />} />
            <Route path="/monitor/config" element={<AlertConfig />} />
          </Routes>
        </div>
      </Content>
    </Layout>
  )
}

function AppRoutes() {
  const { isLoggedIn, loading } = useAuth()

  if (loading) return null

  return (
    <Routes>
      <Route path="/login" element={<Login />} />
      <Route path="/*" element={isLoggedIn ? <AppLayout /> : <Navigate to="/login" />} />
    </Routes>
  )
}

export default function App() {
  return (
    <AuthProvider>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
    </AuthProvider>
  )
}
