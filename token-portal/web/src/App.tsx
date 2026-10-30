import { App as AntApp, ConfigProvider, Spin } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { useEffect, useState } from 'react';
import { Navigate, Route, Routes } from 'react-router-dom';
import FaqPage from './features/faq/FaqPage';
import IframePage from './features/iframe-service/IframePage';
import NoticePage from './features/notice/NoticePage';
import ModelQualityPage from './features/model-quality/ModelQualityPage';
import TokenDetailPage from './features/token-detail/TokenDetailPage';
import TokenQueryPage from './features/token-query/TokenQueryPage';
import { fetchBrand } from './lib/api';
import { applyBrand, BRAND_COLORS } from './lib/brand';
import { SessionProvider, useSession } from './lib/session-context';
import Login from './pages/Login';
import AppLayout from './shell/AppLayout';
import RequireAuth from './shell/RequireAuth';

function RootRedirect() {
  const { session } = useSession();
  return <Navigate to={session ? '/app/notice' : '/login'} replace />;
}

function LoginRoute() {
  const { session, loginSuccess, expiredMessage, clearExpiredMessage } = useSession();
  if (session) return <Navigate to="/app/notice" replace />;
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
 *
 * 启动时先拉 /api/brand，把 TP_BRAND_* 注入前端，再渲染路由，
 * 避免登录页先闪默认「灵妙」再跳业务站文案。
 */
export default function App() {
  const [brandReady, setBrandReady] = useState(false);

  useEffect(() => {
    let cancelled = false;
    void fetchBrand()
      .then((b) => {
        if (!cancelled) applyBrand(b);
      })
      .catch(() => {
        // 失败保留 DEFAULT_BRAND，不阻断登录
      })
      .finally(() => {
        if (!cancelled) setBrandReady(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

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
        {!brandReady ? (
          <div
            style={{
              minHeight: '100vh',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <Spin size="large" />
          </div>
        ) : (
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
                <Route index element={<Navigate to="notice" replace />} />
                <Route path="token" element={<TokenQueryPage />} />
                <Route path="token-detail" element={<TokenDetailPage />} />
                <Route path="faq" element={<FaqPage />} />
                <Route path="notice" element={<NoticePage />} />
                <Route path="model-quality" element={<ModelQualityPage />} />
                <Route path="services/:id" element={<IframePage />} />
              </Route>
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </SessionProvider>
        )}
      </AntApp>
    </ConfigProvider>
  );
}
