import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { Navigate, Route, Routes } from 'react-router-dom';
import { SessionProvider } from './lib/session-context';
import AppLayout from './shell/AppLayout';
import RequireAdmin from './shell/RequireAdmin';
import Detail from './pages/Detail';
import History from './pages/History';
import Login from './pages/Login';
import Overview from './pages/Overview';

export default function App() {
  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        token: {
          // 与 theme.css 的 --brand 保持一致：自绘块读 CSS 变量，
          // antd 控件读这里，两处必须同值
          colorPrimary: '#6d3bef',
          borderRadius: 8,
        },
      }}
    >
      <SessionProvider>
        <Routes>
          <Route path="/login" element={<Login />} />
          <Route element={<AppLayout />}>
            <Route path="/" element={<Overview />} />
            <Route path="/detail/:tier/:model" element={<Detail />} />
            {/* 路由层守卫：仅靠菜单隐藏挡不住直接敲 URL */}
            <Route
              path="/history"
              element={
                <RequireAdmin>
                  <History />
                </RequireAdmin>
              }
            />
          </Route>
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </SessionProvider>
    </ConfigProvider>
  );
}
