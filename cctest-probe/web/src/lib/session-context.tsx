import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { fetchSession } from './api';

interface SessionState {
  isAdmin: boolean;
  loading: boolean;
  /** 嵌入模式：供外站 iframe 使用，只渲染公开内容 */
  embedded: boolean;
  refresh: () => Promise<void>;
}

const SessionContext = createContext<SessionState | null>(null);

/**
 * 管理员状态来自服务端 /api/session，不从 cookie 推断——
 * session 是 HttpOnly 的，前端读不到也不该读。
 *
 * embedded 为真时**强制按普通用户渲染**，即便当前浏览器确实持有管理员
 * 会话。嵌入页是给客户看的信任背书，运维自己打开 iframe 时应当看到
 * 与客户一致的内容；否则"我这儿明明有按钮"会掩盖公开页的真实缺陷。
 * 这只影响渲染，不构成权限边界——真正的闸门在服务端。
 */
export function SessionProvider({
  children,
  embedded = false,
}: {
  children: ReactNode;
  embedded?: boolean;
}) {
  const [isAdmin, setIsAdmin] = useState(false);
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(async () => {
    // 嵌入模式不查会话：既然恒按普通用户渲染，这个请求的结果用不上，
    // 跳过还能少一次跨站 cookie 请求（第三方 cookie 常被浏览器拦掉）。
    if (embedded) {
      setIsAdmin(false);
      setLoading(false);
      return;
    }
    try {
      const { is_admin } = await fetchSession();
      setIsAdmin(is_admin);
    } catch {
      // 拿不到会话状态时按普通用户处理：宁可少给权限，不可多给。
      setIsAdmin(false);
    } finally {
      setLoading(false);
    }
  }, [embedded]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const value = useMemo<SessionState>(
    () => ({ isAdmin: embedded ? false : isAdmin, loading, embedded, refresh }),
    [embedded, isAdmin, loading, refresh],
  );

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionState {
  const ctx = useContext(SessionContext);
  if (!ctx) throw new Error('useSession 必须在 SessionProvider 内使用');
  return ctx;
}
