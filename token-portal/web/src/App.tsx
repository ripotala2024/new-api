import { App as AntApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { Navigate, Route, Routes } from 'react-router-dom';
import TokenQueryPage from './features/token-viewer/TokenQueryPage';
import { BRAND_COLORS } from './lib/brand';
import { SessionProvider, useSession } from './lib/session-context';
import Login from './pages/Login';
import AppLayout from './shell/AppLayout';
import RequireAuth from './shell/RequireAuth';

function RootRedirect() {
  const { session } = useSession();
  return <Navigate to={session ? '/app/token' : '/login'} replace />;
}

function LoginRoute() {
  const { session, loginSuccess, expiredMessage, clearExpiredMessage } = useSession();
  if (session) return <Navigate to="/app/token" replace />;
  return (
    <Login
      initialError={expiredMessage}
      onSuccess={(s) => {
        clearExpiredMessage();
        loginSuccess(s);
      }}
    />
  );
}

/**
 * 门户路由：
 * / → 按会话分流
 * /login → 登录
 * /app/* → 鉴权壳 + 功能页
 */
export default function App() {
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
        <SessionProvider>
          <Routes>
            <Route path="/" element={<RootRedirect />} />
            <Route path="/login" element={<LoginRoute />} />
            <Route
              path="/app"
              element={
                <RequireAuth>
                  <AppLayout />
                </RequireAuth>
              }
            >
              <Route index element={<Navigate to="token" replace />} />
              <Route path="token" element={<TokenQueryPage />} />
              {/* Task 5 接 IframePage；本 task 先回落到令牌查询 */}
              <Route path="services/:id" element={<Navigate to="/app/token" replace />} />
            </Route>
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </SessionProvider>
      </AntApp>
    </ConfigProvider>
  );
}
