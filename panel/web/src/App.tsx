import { BrowserRouter, Routes, Route, Navigate, useNavigate } from 'react-router-dom'
import { Layout, Nav } from '@douyinfe/semi-ui'
import { IconDesktop, IconServer, IconUpload, IconFile, IconPulse, IconSetting } from '@douyinfe/semi-icons'
import Dashboard from './pages/Dashboard'
import Services from './pages/Services'
import Upgrade from './pages/Upgrade'
import Logs from './pages/Logs'
import Traffic from './pages/Traffic'
import Infra from './pages/Infra'
import Config from './pages/Config'
import Login from './pages/Login'
import { useAuth, AuthProvider } from './hooks/useAuth'

const { Sider, Content } = Layout

function AppLayout() {
  const navigate = useNavigate()

  return (
    <Layout style={{ height: '100vh' }}>
      <Sider>
        <Nav
          items={[
            { itemKey: '/', text: '总览', icon: <IconDesktop /> },
            { itemKey: '/services', text: '服务管理', icon: <IconServer /> },
            { itemKey: '/upgrade', text: '升级管理', icon: <IconUpload /> },
            { itemKey: '/logs', text: '日志', icon: <IconFile /> },
            { itemKey: '/traffic', text: '流量监控', icon: <IconPulse /> },
            { itemKey: '/infra', text: '基础设施', icon: <IconServer /> },
            { itemKey: '/config', text: '配置', icon: <IconSetting /> },
          ]}
          onSelect={({ itemKey }) => navigate(itemKey as string)}
          header={{ text: 'New API Panel' }}
          footer={{ collapseButton: true }}
        />
      </Sider>
      <Content style={{ padding: 24, overflow: 'auto' }}>
        <Routes>
          <Route path="/" element={<Dashboard />} />
          <Route path="/services" element={<Services />} />
          <Route path="/upgrade" element={<Upgrade />} />
          <Route path="/logs" element={<Logs />} />
          <Route path="/traffic" element={<Traffic />} />
          <Route path="/infra" element={<Infra />} />
          <Route path="/config" element={<Config />} />
        </Routes>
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
