import { App as AntApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { useEffect, useState } from 'react';
import Dashboard from './pages/Dashboard';
import Login from './pages/Login';
import { clearSession, loadSession } from './lib/api';
import { BRAND_COLORS } from './lib/brand';
import type { Session } from './lib/types';

/**
 * 单页两态：有会话进 Dashboard，否则进 Login。
 * 不引路由库 —— 只有两个视图，且刷新后从 sessionStorage 恢复即可。
 */
export default function App() {
  const [session, setSession] = useState<Session | null>(null);
  const [expiredMessage, setExpiredMessage] = useState('');

  useEffect(() => {
    setSession(loadSession());
  }, []);

  function logout() {
    clearSession();
    setSession(null);
    setExpiredMessage('');
  }

  function handleExpired(message: string) {
    clearSession();
    setSession(null);
    setExpiredMessage(message);
  }

  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        token: {
          colorPrimary: BRAND_COLORS.primary,
          borderRadius: 8,
          fontSize: 14,
          colorBorderSecondary: '#eceef2',
        },
        components: {
          Card: { boxShadow: 'none' },
          Table: { headerBg: '#fafbfc', headerColor: '#8c8c8c', rowHoverBg: '#f7f9fc' },
        },
      }}
    >
      <AntApp>
        {session ? (
          <Dashboard session={session} onLogout={logout} onSessionExpired={handleExpired} />
        ) : (
          <Login
            initialError={expiredMessage}
            onSuccess={(s) => {
              setExpiredMessage('');
              setSession(s);
            }}
          />
        )}
      </AntApp>
    </ConfigProvider>
  );
}
