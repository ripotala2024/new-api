import { useState, useEffect } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { Settings } from 'lucide-react';
import { usePortalLinksGrouped } from '@/api/portalLinks';
import { PortalCard } from './PortalCard';
import { PageHeader } from '@/components/composite/PageHeader';
import { EmptyState } from '@/components/composite/EmptyState';
import { Skeleton } from '@/components/ui/skeleton';
import { Button } from '@/components/ui/button';

export function BrowsePage() {
  const navigate = useNavigate();
  const { data: groups, isLoading, error, refetch } = usePortalLinksGrouped();
  const [active, setActive] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (groups && groups.length > 0 && !active) {
      setActive(groups[0].name);
    }
  }, [groups, active]);

  const goAdmin = () => navigate({ to: '/portal-links' });

  return (
    <div className="p-6">
      <PageHeader
        title="管理门户"
        subtitle="配套系统快捷入口，按分类浏览"
        actions={
          <Button variant="secondary" onClick={goAdmin}>
            <Settings className="h-4 w-4" />管理
          </Button>
        }
      />

      {isLoading ? (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-28 w-full rounded-xl" />
          ))}
        </div>
      ) : error ? (
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState
            variant="error"
            message={`加载失败：${(error as Error).message}`}
            onRetry={() => refetch()}
          />
        </div>
      ) : !groups || groups.length === 0 ? (
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState
            message="暂无配套系统入口"
            action={{ label: '去 Portal 管理添加', onClick: goAdmin }}
          />
        </div>
      ) : (
        <>
          {/* Tab bar */}
          <div className="flex gap-2 border-b border-slate-200">
            {groups.map((g) => (
              <button
                key={g.name}
                type="button"
                onClick={() => setActive(g.name)}
                className={[
                  'px-4 py-2 text-sm font-medium transition-colors',
                  active === g.name
                    ? 'border-b-2 border-blue-600 text-blue-600'
                    : 'text-slate-500 hover:text-slate-700',
                ].join(' ')}
              >
                {g.name}
              </button>
            ))}
          </div>

          {/* Tab panels */}
          {groups.map((g) => (
            <div key={g.name} hidden={active !== g.name} className="mt-4">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
                {g.links.map((l) => (
                  <PortalCard key={l.id} link={l} />
                ))}
              </div>
            </div>
          ))}
        </>
      )}
    </div>
  );
}
