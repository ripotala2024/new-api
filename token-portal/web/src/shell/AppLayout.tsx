import {
  AppstoreOutlined,
  FileTextOutlined,
  KeyOutlined,
  LogoutOutlined,
  NotificationOutlined,
  QuestionCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { Button, Layout, Menu, Space, Typography, theme } from 'antd';
import type { MenuProps } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Outlet, useLocation, useNavigate } from 'react-router-dom';
import Logo from '../components/Logo';
import { fetchServices } from '../lib/api';
import { BRAND } from '../lib/brand';
import { portalI18n } from '../lib/i18n';
import { useRequiredSession } from '../lib/session-context';
import type { ServiceItem } from '../lib/types';

const { Header, Sider, Content } = Layout;
const { Text } = Typography;

const SIDER_WIDTH = 200;

/** 顶栏高度。Header 与 Sider 都要用它算 sticky 偏移，故提取为常量。 */
const HEADER_HEIGHT = 56;

export default function AppLayout() {
  const { t } = useTranslation(undefined, { i18n: portalI18n });
  const { session, logout } = useRequiredSession();
  const navigate = useNavigate();
  const location = useLocation();
  const { token: themeToken } = theme.useToken();
  const [services, setServices] = useState<ServiceItem[]>([]);

  useEffect(() => {
    let cancelled = false;
    void fetchServices()
      .then((items) => {
        if (!cancelled) setServices(items);
      })
      .catch(() => {
        // 菜单扩展失败不阻断内置「令牌查询」
        if (!cancelled) setServices([]);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const selectedKey = useMemo(() => {
    if (location.pathname.startsWith('/app/services/')) {
      const id = location.pathname.slice('/app/services/'.length).split('/')[0];
      return id ? `svc:${id}` : 'token';
    }
    if (location.pathname.startsWith('/app/token-detail')) return 'token-detail';
    if (location.pathname.startsWith('/app/faq')) return 'faq';
    if (location.pathname.startsWith('/app/notice')) return 'notice';
    if (location.pathname.startsWith('/app/model-quality')) return 'model-quality';
    return 'token';
  }, [location.pathname]);

  const menuItems = useMemo(() => {
    const items: MenuProps['items'] = [
      {
        key: 'notice',
        icon: <NotificationOutlined />,
        label: '平台公告',
      },
      {
        type: 'group',
        label: '内置服务',
        children: [
          {
            key: 'token',
            icon: <KeyOutlined />,
            label: '令牌查询',
          },
          {
            key: 'token-detail',
            icon: <FileTextOutlined />,
            label: '令牌详情',
          },
          {
            key: 'model-quality',
            icon: <SafetyCertificateOutlined />,
            label: t('Model quality (testing)'),
          },
        ],
      },
    ];
    // 无扩展服务时隐藏整组，避免空分组占位
    if (services.length > 0) {
      items.push({
        type: 'group',
        label: '扩展服务',
        children: services.map((s) => ({
          key: `svc:${s.id}`,
          icon: <AppstoreOutlined />,
          label: s.title,
        })),
      });
    }
    items.push({
      type: 'group',
      label: '帮助与支持',
      children: [
        {
          key: 'faq',
          icon: <QuestionCircleOutlined />,
          label: '常见问题',
        },
      ],
    });
    return items;
  }, [services, t]);

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Header
        style={{
          height: HEADER_HEIGHT,
          lineHeight: 'normal',
          padding: '0 20px',
          background: '#fff',
          borderBottom: `1px solid ${themeToken.colorBorderSecondary}`,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 16,
          position: 'sticky',
          top: 0,
          zIndex: 20,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
          <Logo size={26} />
          <span style={{ fontSize: 15, fontWeight: 600, whiteSpace: 'nowrap' }}>
            {BRAND.short}
          </span>
          <span style={{ color: '#d9d9d9' }}>/</span>
          <span style={{ fontSize: 14, color: '#595959', whiteSpace: 'nowrap' }}>
            {BRAND.product}
          </span>
        </div>
        <Space size={12} wrap>
          <Text type="secondary" style={{ fontSize: 13 }} ellipsis>
            {session.stationName}
            {session.tokenName ? ` · ${session.tokenName}` : ''}
          </Text>
          <Button size="small" icon={<LogoutOutlined />} onClick={logout}>
            退出
          </Button>
        </Space>
      </Header>

      <Layout>
        <Sider
          width={SIDER_WIDTH}
          breakpoint="md"
          collapsedWidth={0}
          style={{
            background: '#fff',
            borderRight: `1px solid ${themeToken.colorBorderSecondary}`,
            // 侧栏钉在顶栏之下：不加这层定位时它是普通 flex 子项，会被
            // Content 拉高并随页面一起滚出视口。高度扣掉顶栏，菜单项过多
            // 时由侧栏内部滚动，不影响右侧内容区。
            position: 'sticky',
            top: HEADER_HEIGHT,
            height: `calc(100vh - ${HEADER_HEIGHT}px)`,
            overflow: 'auto',
          }}
        >
          <Menu
            mode="inline"
            selectedKeys={[selectedKey]}
            items={menuItems}
            style={{ height: '100%', borderInlineEnd: 0, paddingTop: 8 }}
            onClick={({ key }) => {
              if (key === 'token') {
                navigate('/app/token');
                return;
              }
              if (key === 'token-detail') {
                navigate('/app/token-detail');
                return;
              }
              if (key === 'faq') {
                navigate('/app/faq');
                return;
              }
              if (key === 'notice') {
                navigate('/app/notice');
                return;
              }
              if (key === 'model-quality') {
                navigate('/app/model-quality');
                return;
              }
              if (key.startsWith('svc:')) {
                navigate(`/app/services/${key.slice(4)}`);
              }
            }}
          />
        </Sider>

        <Content style={{ background: '#f5f7fb', minHeight: 0 }}>
          <Outlet />
        </Content>
      </Layout>
    </Layout>
  );
}
