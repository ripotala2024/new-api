import {
  DashboardOutlined,
  HeartOutlined,
  HistoryOutlined,
  LoginOutlined,
  LogoutOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { Button, Layout, Menu, Typography, message } from 'antd';
import type { MenuProps } from 'antd';
import { useMemo } from 'react';
import { Outlet, useLocation, useNavigate } from 'react-router-dom';
import { logout } from '../lib/api';
import { useSession } from '../lib/session-context';

const { Header, Sider, Content } = Layout;
const { Text } = Typography;

const SIDER_WIDTH = 190;
const HEADER_HEIGHT = 56;

/** 菜单 key → 路由。未命中回总览，这样新增菜单项忘了登记也不会跳到空白页。 */
const MENU_PATHS: Record<string, string> = {
  overview: '/',
  availability: '/availability',
  history: '/history',
  settings: '/settings',
};

export default function AppLayout() {
  const { isAdmin, refresh } = useSession();
  const navigate = useNavigate();
  const location = useLocation();

  const selectedKey = useMemo(() => {
    if (location.pathname.startsWith('/availability')) return 'availability';
    if (location.pathname.startsWith('/history')) return 'history';
    if (location.pathname.startsWith('/settings')) return 'settings';
    return 'overview';
  }, [location.pathname]);

  // 普通用户只有「模型质量」一项。「检测历史」整项不渲染而非置灰：
  // 置灰会引出"为什么点不了"的疑问，也给了端点线索。
  const menuItems = useMemo<MenuProps['items']>(() => {
    // 可用性对两种角色都可见，与质量同级：可用率是对外的信任背书。
    // 两项都点明检测的是哪个维度——并列之后，"总览"不再说明它总览什么。
    const items: MenuProps['items'] = [
      { key: 'overview', icon: <DashboardOutlined />, label: '模型质量' },
      { key: 'availability', icon: <HeartOutlined />, label: '可用性' },
    ];
    if (isAdmin) {
      items.push({ key: 'history', icon: <HistoryOutlined />, label: '检测历史' });
      items.push({ key: 'settings', icon: <SettingOutlined />, label: '检测配置' });
    }
    return items;
  }, [isAdmin]);

  const handleLogout = async () => {
    try {
      await logout();
      await refresh();
      message.success('已退出管理员模式');
      navigate('/');
    } catch {
      message.error('退出失败');
    }
  };

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Header
        style={{
          height: HEADER_HEIGHT,
          lineHeight: `${HEADER_HEIGHT}px`,
          background: '#fff',
          borderBottom: '1px solid var(--border)',
          padding: '0 20px',
          display: 'flex',
          alignItems: 'center',
          gap: 12,
          position: 'sticky',
          top: 0,
          zIndex: 10,
        }}
      >
        <span
          style={{
            width: 26,
            height: 26,
            borderRadius: 7,
            background: 'var(--brand)',
            color: '#fff',
            display: 'grid',
            placeItems: 'center',
            fontSize: 13,
          }}
        >
          ◈
        </span>
        <Text strong style={{ fontSize: 15 }}>
          模型质量监控
        </Text>
        <div style={{ flex: 1 }} />
        {isAdmin ? (
          <>
            <Text type="secondary" style={{ fontSize: 12 }}>
              管理员
            </Text>
            <Button size="small" icon={<LogoutOutlined />} onClick={handleLogout}>
              退出
            </Button>
          </>
        ) : (
          <Button
            size="small"
            type="primary"
            icon={<LoginOutlined />}
            onClick={() => navigate('/login')}
          >
            管理员登录
          </Button>
        )}
      </Header>

      <Layout>
        <Sider
          width={SIDER_WIDTH}
          theme="light"
          style={{
            borderRight: '1px solid var(--border)',
            position: 'sticky',
            top: HEADER_HEIGHT,
            height: `calc(100vh - ${HEADER_HEIGHT}px)`,
          }}
        >
          <Menu
            mode="inline"
            selectedKeys={[selectedKey]}
            items={menuItems}
            style={{ borderInlineEnd: 'none', paddingTop: 10 }}
            onClick={({ key }) => navigate(MENU_PATHS[key] ?? '/')}
          />
        </Sider>

        <Content style={{ background: 'var(--bg)', minWidth: 0 }}>
          <Outlet />
        </Content>
      </Layout>
    </Layout>
  );
}
