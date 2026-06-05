import { useState, useEffect } from 'react';
import { usePortalLinksGrouped } from '@/api/portalLinks';
import { PortalCard } from './PortalCard';

export function BrowsePage() {
  const { data: groups, isLoading, error } = usePortalLinksGrouped();
  const [active, setActive] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (groups && groups.length > 0 && !active) {
      setActive(groups[0].name);
    }
  }, [groups, active]);

  if (isLoading) {
    return <div className="p-6 text-neutral-500">加载中…</div>;
  }
  if (error) {
    return (
      <div className="p-6 text-red-600">
        加载失败：{(error as Error).message}
      </div>
    );
  }
  if (!groups || groups.length === 0) {
    return (
      <div className="p-6 text-neutral-500">
        暂无配套系统入口，请前往
        <a href="/_admin/portal-links" className="ml-1 text-blue-600 hover:underline">
          /_admin/portal-links
        </a>
        配置。
      </div>
    );
  }

  return (
    <div className="p-6">
      {/* Tab bar */}
      <div className="flex gap-2 border-b border-neutral-200">
        {groups.map((g) => (
          <button
            key={g.name}
            type="button"
            onClick={() => setActive(g.name)}
            className={[
              'px-4 py-2 text-sm font-medium transition-colors',
              active === g.name
                ? 'border-b-2 border-blue-600 text-blue-600'
                : 'text-neutral-500 hover:text-neutral-700',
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
    </div>
  );
}
