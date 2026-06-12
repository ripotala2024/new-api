// 令牌筛选条：基于 composite FilterBar 组合（搜索/下拉/数值区间/日期区间），
// 保留「查询/重置」提交语义——筛选项编辑不即时生效，点查询才提交到 URL。
import { useState } from 'react';
import { FilterBar, type RangeValue } from '@/components/composite/FilterBar';
import { Button } from '@/components/ui/button';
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
  const [quota, setQuota] = useState<RangeValue>({
    from: initial.quota_min !== undefined ? String(initial.quota_min) : '',
    to: initial.quota_max !== undefined ? String(initial.quota_max) : '',
  });
  const [created, setCreated] = useState<RangeValue>({ from: '', to: '' });

  const handleSubmit = () => {
    const next: TokenQueryParams = { page: 1, page_size: initial.page_size };
    if (userInput.trim()) {
      const asInt = Number(userInput);
      if (Number.isInteger(asInt) && asInt > 0) next.user_id = asInt;
      else next.username = userInput.trim();
    }
    if (status !== '') next.status = Number(status);
    if (quota.from !== '') next.quota_min = Number(quota.from);
    if (quota.to !== '') next.quota_max = Number(quota.to);
    if (created.from) next.created_after = Math.floor(new Date(created.from).getTime() / 1000);
    if (created.to) next.created_before = Math.floor(new Date(created.to).getTime() / 1000);
    onSubmit(next);
  };

  const handleReset = () => {
    setUserInput('');
    setStatus('');
    setQuota({ from: '', to: '' });
    setCreated({ from: '', to: '' });
    onSubmit({ page: 1, page_size: initial.page_size });
  };

  return (
    <FilterBar
      search={{
        value: userInput,
        onChange: setUserInput,
        placeholder: '用户 ID / 用户名（数字=ID，文本=模糊）',
      }}
      selects={[
        {
          value: status,
          onChange: setStatus,
          placeholder: '全部状态',
          options: [
            { label: '启用', value: '1' },
            { label: '禁用', value: '2' },
          ],
        },
      ]}
      numberRanges={[
        { label: '额度', value: quota, onChange: setQuota },
      ]}
      dateRanges={[
        { label: '创建', value: created, onChange: setCreated },
      ]}
    >
      <div className="ml-auto flex items-center gap-2">
        <span className="text-sm text-slate-500">共 {totalCount} 条</span>
        <Button size="sm" onClick={handleSubmit}>查询</Button>
        <Button size="sm" variant="secondary" onClick={handleReset}>重置</Button>
      </div>
    </FilterBar>
  );
}
