// ops-site/web/src/features/token/components/TokenFilterBar.tsx
import { useState } from 'react';
import type { TokenQueryParams } from '../types';

interface Props {
  initial: TokenQueryParams;
  totalCount: number;
  onSubmit: (next: TokenQueryParams) => void;
}

export function TokenFilterBar({ initial, totalCount, onSubmit }: Props) {
  const [userInput, setUserInput] = useState(
    initial.user_id ? String(initial.user_id) : initial.username ?? ''
  );
  const [status, setStatus] = useState<string>(
    initial.status === undefined ? '' : String(initial.status)
  );
  const [quotaMin, setQuotaMin] = useState<string>(
    initial.quota_min !== undefined ? String(initial.quota_min) : ''
  );
  const [quotaMax, setQuotaMax] = useState<string>(
    initial.quota_max !== undefined ? String(initial.quota_max) : ''
  );
  const [createdAfter, setCreatedAfter] = useState<string>('');
  const [createdBefore, setCreatedBefore] = useState<string>('');

  const handleSubmit = () => {
    const next: TokenQueryParams = { page: 1, page_size: initial.page_size };
    if (userInput.trim()) {
      const asInt = Number(userInput);
      if (Number.isInteger(asInt) && asInt > 0) next.user_id = asInt;
      else next.username = userInput.trim();
    }
    if (status !== '') next.status = Number(status);
    if (quotaMin !== '') next.quota_min = Number(quotaMin);
    if (quotaMax !== '') next.quota_max = Number(quotaMax);
    if (createdAfter) next.created_after = Math.floor(new Date(createdAfter).getTime() / 1000);
    if (createdBefore) next.created_before = Math.floor(new Date(createdBefore).getTime() / 1000);
    onSubmit(next);
  };

  const handleReset = () => {
    setUserInput('');
    setStatus('');
    setQuotaMin('');
    setQuotaMax('');
    setCreatedAfter('');
    setCreatedBefore('');
    onSubmit({ page: 1, page_size: initial.page_size });
  };

  return (
    <div className="flex flex-wrap items-end gap-3 rounded border border-gray-200 bg-white p-4">
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">用户 ID / 用户名</span>
        <input
          className="rounded border px-2 py-1"
          value={userInput}
          onChange={(e) => setUserInput(e.target.value)}
          placeholder="数字=ID，文本=用户名模糊"
        />
      </label>
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">状态</span>
        <select
          className="rounded border px-2 py-1"
          value={status}
          onChange={(e) => setStatus(e.target.value)}
        >
          <option value="">全部</option>
          <option value="1">启用</option>
          <option value="2">禁用</option>
        </select>
      </label>
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">额度区间</span>
        <div className="flex gap-1">
          <input
            type="number"
            className="w-24 rounded border px-2 py-1"
            value={quotaMin}
            onChange={(e) => setQuotaMin(e.target.value)}
            placeholder="最小"
          />
          <input
            type="number"
            className="w-24 rounded border px-2 py-1"
            value={quotaMax}
            onChange={(e) => setQuotaMax(e.target.value)}
            placeholder="最大"
          />
        </div>
      </label>
      <label className="flex flex-col text-sm">
        <span className="mb-1 text-gray-600">创建时间</span>
        <div className="flex gap-1">
          <input type="date" className="rounded border px-2 py-1" value={createdAfter} onChange={(e) => setCreatedAfter(e.target.value)} />
          <input type="date" className="rounded border px-2 py-1" value={createdBefore} onChange={(e) => setCreatedBefore(e.target.value)} />
        </div>
      </label>
      <div className="ml-auto flex items-center gap-2">
        <span className="text-sm text-gray-500">共 {totalCount} 条</span>
        <button className="rounded bg-blue-600 px-3 py-1 text-sm text-white" onClick={handleSubmit}>查询</button>
        <button className="rounded border px-3 py-1 text-sm" onClick={handleReset}>重置</button>
      </div>
    </div>
  );
}
