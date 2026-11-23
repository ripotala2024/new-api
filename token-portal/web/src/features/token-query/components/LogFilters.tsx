import { SearchOutlined } from '@ant-design/icons';
import { Button, DatePicker, Input, message, Segmented, Space } from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useState } from 'react';

const { RangePicker } = DatePicker;

/** 快捷时间区间。custom 表示由 RangePicker 指定。 */
export type RangeKey = 'today' | '7d' | '30d' | 'custom';

/**
 * 自定义区间最长跨度（含首尾的自然日数）。
 *
 * 比后端 maxRangeDays（60）更严：日志量大时 60 天跨度查询会明显拖慢主站，
 * 前端先卡住，后端上限仅作兜底。
 *
 * 取 31 而非 30：大月有 31 天，卡在 30 会让「查完整的 1 月/3 月/8 月」
 * 差最后一天选不上。
 */
export const MAX_RANGE_DAYS = 31;

export interface FilterValue {
  range: RangeKey;
  modelName: string;
  startSec: number;
  endSec: number;
}

const QUICK_OPTIONS: { label: string; value: RangeKey }[] = [
  { label: '当日', value: 'today' },
  { label: '近 7 天', value: '7d' },
  { label: '近 1 个月', value: '30d' },
  { label: '自定义', value: 'custom' },
];

// 暂时仅展示「当日」入口以减轻主站大跨度日志查询压力，保留其余逻辑便于后续恢复
const VISIBLE_QUICK_OPTIONS = QUICK_OPTIONS.filter((o) => o.value === 'today');

/**
 * 把快捷区间换算成秒级时间戳。
 *
 * 「当日」按自然日起点（00:00）而非「24 小时内」—— 用户看「当日消耗」
 * 期望的是今天零点至今，与账单口径一致。
 */
export function resolveRange(range: Exclude<RangeKey, 'custom'>): {
  startSec: number;
  endSec: number;
} {
  const now = dayjs();
  const start =
    range === 'today'
      ? now.startOf('day')
      : now.subtract(range === '7d' ? 7 : 30, 'day');
  return { startSec: start.unix(), endSec: now.unix() };
}

export function defaultFilter(): FilterValue {
  // 默认当日：与账单/运营看盘口径一致，打开页面即看今天
  return { range: 'today', modelName: '', ...resolveRange('today') };
}

/**
 * 当前筛选的可读描述，供统计卡片标注取值范围。
 *
 * 筛选栏位于统计下方，若不标注，用户看不出上方数字受它约束。
 */
export function rangeLabel(f: FilterValue): string {
  const base =
    f.range === 'custom'
      ? f.startSec > 0
        ? `${dayjs.unix(f.startSec).format('MM-DD')} 至 ${dayjs.unix(f.endSec).format('MM-DD')}`
        : '自定义区间'
      : (QUICK_OPTIONS.find((o) => o.value === f.range)?.label ?? '');
  return f.modelName ? `${base} · ${f.modelName}` : base;
}

interface Props {
  value: FilterValue;
  loading: boolean;
  onChange: (next: FilterValue) => void;
}

export default function LogFilters({ value, loading, onChange }: Props) {
  // 模型名用本地态：避免每敲一个字就打一次上游查询
  const [modelDraft, setModelDraft] = useState(value.modelName);

  function applyQuick(range: RangeKey) {
    if (range === 'custom') {
      // 切到自定义时不立即查询，等用户选完区间再触发
      onChange({ ...value, range });
      return;
    }
    onChange({ ...value, range, ...resolveRange(range) });
  }

  function applyModel() {
    const next = modelDraft.trim();
    if (next === value.modelName) return;
    onChange({ ...value, modelName: next });
  }

  function applyDates(dates: [Dayjs | null, Dayjs | null] | null) {
    const [from, to] = dates ?? [];
    if (!from || !to) return;
    // 含首尾整日：起点取当日 00:00，终点取当日 23:59:59
    let startSec = from.startOf('day').unix();
    let endSec = to.endOf('day').unix();
    // 与后端 clampRange 一致：跨度超上限时保留起点、收窄终点
    const maxSpan = MAX_RANGE_DAYS * 24 * 3600;
    if (endSec - startSec > maxSpan) {
      endSec = startSec + maxSpan;
      message.warning(`自定义区间最长 ${MAX_RANGE_DAYS} 天，已自动收窄`);
    }
    onChange({
      ...value,
      range: 'custom',
      startSec,
      endSec,
    });
  }

  const customValue: [Dayjs, Dayjs] | undefined =
    value.range === 'custom' && value.startSec > 0
      ? [dayjs.unix(value.startSec), dayjs.unix(value.endSec)]
      : undefined;

  return (
    <Space size={12} wrap>
      <Segmented
        value={value.range}
        options={VISIBLE_QUICK_OPTIONS}
        disabled={loading}
        onChange={(v) => applyQuick(v as RangeKey)}
      />

      {value.range === 'custom' && (
        <RangePicker
          value={customValue}
          onChange={(dates) => applyDates(dates as [Dayjs | null, Dayjs | null] | null)}
          disabled={loading}
          allowClear={false}
          // 不允许选未来：日志不会有未来记录，放开只会查出空结果
          maxDate={dayjs()}
          // info.from 是「已点的那一端」，由 antd 维护（5.14+）。
          // 不要改回自存 anchor + onCalendarChange：那样每点一下日历都会
          // 重渲染父级并用受控 value 覆盖掉未完成的选择，表现为刚选的起点
          // 跳回上一次已提交的日期。
          disabledDate={(current, { from }) => {
            if (!current) return false;
            if (current.isAfter(dayjs(), 'day')) return true;
            if (!from) return false;
            // 含首尾最多 MAX_RANGE_DAYS 个自然日：与已选端相距 31 天起禁用，
            // 故 8-01 可选到 8-31（diff=30），9-01 起不可选
            return (
              Math.abs(current.startOf('day').diff(from.startOf('day'), 'day')) >= MAX_RANGE_DAYS
            );
          }}
          placeholder={['开始日期', '结束日期']}
        />
      )}

      <Space.Compact>
        <Input
          value={modelDraft}
          onChange={(e) => {
            setModelDraft(e.target.value);
            // 点 allowClear 的 × 不触发 onPressEnter，故清空时立即生效，
            // 否则用户以为已重置但列表仍是筛选后的
            if (e.target.value === '' && value.modelName !== '') {
              onChange({ ...value, modelName: '' });
            }
          }}
          onPressEnter={applyModel}
          // 模糊匹配由后端补通配符，输入 gpt 即可命中 gpt-4o
          placeholder="模型名称（支持模糊）"
          allowClear
          disabled={loading}
          style={{ width: 200 }}
          prefix={<SearchOutlined style={{ color: '#bfbfbf' }} />}
        />
        <Button onClick={applyModel} loading={loading}>
          查询
        </Button>
      </Space.Compact>
    </Space>
  );
}
