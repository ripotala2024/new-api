import { createRootRoute, Outlet, useNavigate } from '@tanstack/react-router';
import { TanStackRouterDevtools } from '@tanstack/router-devtools';
import { clearCredentials } from '@/lib/auth';
import { AppShell } from '@/components/layout/AppShell';
import '../styles/global.css';

export const Route = createRootRoute({ component: RootLayout });

function RootLayout() {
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
