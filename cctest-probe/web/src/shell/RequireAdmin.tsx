import { Navigate } from 'react-router-dom';
import type { ReactNode } from 'react';
import { useSession } from '../lib/session-context';

/**
 * 仅管理员可见的路由守卫。
 *
 * 路由层必须挡，不能只靠"菜单里没入口"——用户直接敲 URL 就绕过了。
 * 服务端对应端点同样返回 401，这里只是避免渲染出空白页面。
 */
export default function RequireAdmin({ children }: { children: ReactNode }) {
  const { isAdmin, loading } = useSession();

  if (loading) return null;
  if (!isAdmin) return <Navigate to="/" replace />;
  return <>{children}</>;
}
