import { createFileRoute, Outlet, redirect, useNavigate } from '@tanstack/react-router';
import { TanStackRouterDevtools } from '@tanstack/router-devtools';
import { AppShell } from '@/components/layout/AppShell';
import { clearCredentials, resolveAuthState } from '@/lib/auth';

export const Route = createFileRoute('/_app')({
  beforeLoad: ({ location }) => {
    const auth = resolveAuthState();
    const hasCookieHint = !!document.cookie.match(/(?:^|; )session=/);
    if (!auth.uid && !hasCookieHint) {
      throw redirect({
        to: '/auth/login',
        // search.reason 类型在 Task 5 扩 login.tsx validateSearch 后正式收敛；
        // 此处用 `as never` 绕过 search 类型严格校验，behavior 不变。
        search: {
          redirect: location.href,
          reason: 'unauthenticated',
        } as never,
      });
    }
    return { auth };
  },
  component: AppLayout,
});

function AppLayout() {
  const navigate = useNavigate();
  function handleLogout() {
    clearCredentials();
    navigate({ to: '/auth/login' });
  }
  return (
    <AppShell onLogout={handleLogout}>
      <Outlet />
      {import.meta.env.DEV && <TanStackRouterDevtools />}
    </AppShell>
  );
}
