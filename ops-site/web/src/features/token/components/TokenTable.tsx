// ops-site/web/src/features/token/components/TokenTable.tsx
import { useRef } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import { TokenStatus } from '../constants';
import type { TokenDTO } from '../types';

interface Props {
  rows: TokenDTO[];
  onDisable: (token: TokenDTO) => void;
  onEnable: (token: TokenDTO) => void;
  onOpenDetail: (token: TokenDTO) => void;
}

const ROW_H = 44;

export function TokenTable({ rows, onDisable, onEnable, onOpenDetail }: Props) {
  const parentRef = useRef<HTMLDivElement>(null);
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => parentRef.current,
    estimateSize: () => ROW_H,
    overscan: 10,
  });

  return (
    <div className="rounded border border-gray-200 bg-white">
      <div className="grid grid-cols-[1fr_1fr_80px_180px_140px_180px] gap-2 border-b bg-gray-50 px-3 py-2 text-xs font-medium text-gray-600">
        <div>Token</div>
        <div>用户</div>
        <div>状态</div>
        <div>额度</div>
        <div>创建时间</div>
        <div>操作</div>
      </div>
      <div ref={parentRef} className="h-[calc(100vh-260px)] overflow-auto">
        <div style={{ height: v.getTotalSize(), position: 'relative' }}>
          {v.getVirtualItems().map((vi) => {
            const t = rows[vi.index];
            const used = t.quota === 0 ? 0 : (t.used_quota / t.quota) * 100;
            return (
              <div
                key={t.id}
                className="grid grid-cols-[1fr_1fr_80px_180px_140px_180px] items-center gap-2 border-b px-3 text-sm hover:bg-gray-50"
                style={{
                  position: 'absolute',
                  top: 0,
                  left: 0,
                  width: '100%',
                  height: vi.size,
                  transform: `translateY(${vi.start}px)`,
                }}
              >
                <div className="font-mono">{t.key}</div>
                <div>
                  {t.username} <span className="text-gray-400">(#{t.user_id})</span>
                </div>
                <div>
                  {t.status === TokenStatus.Enabled ? (
                    <span className="rounded bg-green-100 px-2 py-0.5 text-xs text-green-700">启用</span>
                  ) : (
                    <span className="rounded bg-gray-200 px-2 py-0.5 text-xs text-gray-600">禁用</span>
                  )}
                </div>
                <div className={used > 80 ? 'text-red-600' : ''}>
                  {t.used_quota.toLocaleString()} / {t.quota.toLocaleString()}
                </div>
                <div className="text-gray-500">{new Date(t.created_time * 1000).toLocaleString('zh-CN')}</div>
                <div className="flex gap-1">
                  {t.status === TokenStatus.Enabled ? (
                    <button className="rounded border px-2 py-0.5 text-xs text-red-600" onClick={() => onDisable(t)}>禁用</button>
                  ) : (
                    <button className="rounded border px-2 py-0.5 text-xs text-green-700" onClick={() => onEnable(t)}>启用</button>
                  )}
                  <button className="rounded border px-2 py-0.5 text-xs" onClick={() => onOpenDetail(t)}>详情</button>
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
