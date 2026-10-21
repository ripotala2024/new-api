import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { Navigate, Outlet, Route, Routes } from 'react-router-dom';
import { SessionProvider } from './lib/session-context';
import AppLayout from './shell/AppLayout';
import EmbedLayout from './shell/EmbedLayout';
import RequireAdmin from './shell/RequireAdmin';
import Availability from './pages/Availability';
import Detail from './pages/Detail';
import History from './pages/History';
import Login from './pages/Login';
import Overview from './pages/Overview';
import Settings from './pages/Settings';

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
      <Routes>
        {/* 嵌入模式自成一棵路由树，套的是不带顶栏/菜单的外壳。
            SessionProvider 另开一个并置 embedded：它会强制按普通用户
            渲染，运维自己打开 iframe 时看到的与客户一致。
            这里刻意只挂总览一个页面——嵌入页不该有详情、历史、登录的入口。 */}
        <Route
          path="/embed"
          element={
            <SessionProvider embedded>
              <EmbedLayout />
            </SessionProvider>
          }
        >
          <Route index element={<Overview />} />
          {/* 可用性的独立嵌入页。一个页面一条嵌入路由：宿主页决定嵌哪个，
              两个嵌入页之间刻意不互相链接（嵌入页没有导航）。
              /embed 的地址不动——嵌入方已经在用它。

              **必须排在下面的通配之前**：排在后面会被吞掉并静默跳回质量
              总览，表现像"路由没生效"而让人去改别的地方。 */}
          <Route path="availability" element={<Availability />} />
          {/* /embed 下的任何子路径都收回嵌入总览。不加这条会落到最外层的
              通配路由跳 "/"，于是嵌入方拼错一个子路径，客户页面上就冒出
              顶栏和「管理员登录」按钮。 */}
          <Route path="*" element={<Navigate to="/embed" replace />} />
        </Route>

        <Route
          element={
            <SessionProvider>
              <RouteShell />
            </SessionProvider>
          }
        >
          <Route path="/login" element={<Login />} />
          <Route element={<AppLayout />}>
            <Route path="/" element={<Overview />} />
            {/* 可用性看板是双角色页面，与总览同级，不加 RequireAdmin：
                可用率是对外的信任背书，内部细节由服务端脱敏挡住。 */}
            <Route path="/availability" element={<Availability />} />
            {/* 详情页含检测历史与原始报文入口，故与 /history 同样加守卫：
                卡片上不渲染链接挡不住直接敲 URL。 */}
            <Route
              path="/detail/:tier/:model"
              element={
                <RequireAdmin>
                  <Detail />
                </RequireAdmin>
              }
            />
            <Route
              path="/history"
              element={
                <RequireAdmin>
                  <History />
                </RequireAdmin>
              }
            />
            {/* 配置页能改检测节奏，直接影响花费，守卫与 /history 同级。 */}
            <Route
              path="/settings"
              element={
                <RequireAdmin>
                  <Settings />
                </RequireAdmin>
              }
            />
          </Route>
          <Route path="*" element={<Navigate to="/" replace />} />
        </Route>
      </Routes>
    </ConfigProvider>
  );
}

/**
 * 普通模式下的嵌套路由出口。
 *
 * 需要这一层是因为 SessionProvider 必须包住 /login 与 AppLayout 两棵子树，
 * 而 react-router 的布局路由只认 <Outlet />，Provider 不会自动透传。
 */
function RouteShell() {
  return <Outlet />;
}
