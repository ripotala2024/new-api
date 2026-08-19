import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { clearSession, loadSession, saveSession } from './api';
import type { Session } from './types';

type SessionContextValue = {
  session: Session | null;
  /** 登录成功：写入 storage 并进入已认证态 */
  loginSuccess: (s: Session) => void;
  logout: () => void;
  /** 令牌失效：清会话并记下提示，登录页展示 */
  onSessionExpired: (message: string) => void;
  expiredMessage: string;
  clearExpiredMessage: () => void;
};

const SessionContext = createContext<SessionContextValue | null>(null);

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(null);
  const [expiredMessage, setExpiredMessage] = useState('');
  const [hydrated, setHydrated] = useState(false);

  useEffect(() => {
    setSession(loadSession());
    setHydrated(true);
  }, []);

  const loginSuccess = useCallback((s: Session) => {
    saveSession(s);
    setExpiredMessage('');
    setSession(s);
  }, []);

  const logout = useCallback(() => {
    clearSession();
    setSession(null);
    setExpiredMessage('');
  }, []);

  const onSessionExpired = useCallback((message: string) => {
    clearSession();
    setSession(null);
    setExpiredMessage(message);
  }, []);

  const clearExpiredMessage = useCallback(() => setExpiredMessage(''), []);

  const value = useMemo(
    () => ({
      session,
      loginSuccess,
      logout,
      onSessionExpired,
      expiredMessage,
      clearExpiredMessage,
    }),
    [session, loginSuccess, logout, onSessionExpired, expiredMessage, clearExpiredMessage],
  );

  // 等 sessionStorage 读完再渲染路由，避免已登录用户闪一下登录页
  if (!hydrated) return null;

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionContextValue {
  const ctx = useContext(SessionContext);
  if (!ctx) throw new Error('useSession 必须在 SessionProvider 内使用');
  return ctx;
}

/** 仅在已鉴权布局内使用；session 保证非空 */
export function useRequiredSession(): {
  session: Session;
  logout: () => void;
  onSessionExpired: (message: string) => void;
} {
  const { session, logout, onSessionExpired } = useSession();
  if (!session) throw new Error('useRequiredSession 要求已登录');
  return { session, logout, onSessionExpired };
}
