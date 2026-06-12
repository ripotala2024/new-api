import { createRootRoute, Outlet } from '@tanstack/react-router';
import { TanStackRouterDevtools } from '@tanstack/router-devtools';
import '../styles/global.css';

// 根布局只负责全局样式与 devtools。
// 业务区壳层（侧栏/顶栏/凭据预检）在 routes/_app.tsx；auth 页面不套壳。
export const Route = createRootRoute({ component: RootLayout });

function RootLayout() {
  return (
    <>
      <Outlet />
      {import.meta.env.DEV && <TanStackRouterDevtools />}
    </>
  );
}
