import type { ReactNode } from 'react';
import { Sidebar } from './Sidebar';
import { Topbar } from './Topbar';
import { ConfirmHost } from '@/components/composite/ConfirmHost';
import { HealthBanner } from '@/features/admin/components/health-banner';

interface AppShellProps { onLogout: () => void; children: ReactNode; }

export function AppShell({ onLogout, children }: AppShellProps) {
  return (
    <div className="flex h-screen bg-slate-50">
      <Sidebar />
      <div className="flex flex-1 flex-col overflow-hidden">
        <HealthBanner />
        <Topbar onLogout={onLogout} />
        <main className="flex-1 overflow-auto p-6">{children}</main>
      </div>
      <ConfirmHost />
    </div>
  );
}
