import { Card, Segmented, Table, Tag, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { formatMillis, formatNumber, formatQuota, formatTime } from '../../../lib/format';
import { LogType, type LogRow } from '../../../lib/types';

const { Text } = Typography;

const TYPE_META: Record<number, { label: string; color: string }> = {
  [LogType.TopUp]: { label: '充值', color: 'success' },
  [LogType.Consume]: { label: '消费', color: 'blue' },
  [LogType.Manage]: { label: '管理', color: 'default' },
  [LogType.System]: { label: '系统', color: 'default' },
  [LogType.Error]: { label: '错误', color: 'error' },
};

const TYPE_OPTIONS = [
  { label: '消费', value: LogType.Consume },
  { label: '错误', value: LogType.Error },
  { label: '充值', value: LogType.TopUp },
  { label: '全部', value: 0 },
];

/** 站点计费展示配置，用于把日志里的 quota 原始整数换算成金额。 */
interface QuotaDisplay {
  /** 每单位货币对应多少 quota，主站缺省 500000 = 1 美元 */
  perUnit: number;
  symbol: string;
  isTokens: boolean;
}

/**
 * 列定义依赖站点展示配置，故用工厂函数而非常量。
 *
 * 额度列必须与概览卡片同口径：概览已按站点配置换算成金额，日志若直接透传
 * quota 原始整数，同一笔消费在两处会显示成两个数（如 6887 与 $0.0138）。
 */
function buildColumns(display: QuotaDisplay): ColumnsType<LogRow> {
  return [
    {
      title: '时间',
      dataIndex: 'created_at',
      width: 172,
      render: (sec: number) => formatTime(sec),
    },
    {
      title: '类型',
      dataIndex: 'type',
      width: 80,
      render: (type: number) => {
        const meta = TYPE_META[type] ?? { label: '未知', color: 'default' };
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      // 定宽 180：模型名多在 20 字符内，超出由 ellipsis 截断并靠 title 兜底。
      // 不留成弹性列——宽屏下剩余空间会全灌给它一列，比定宽还宽。
      title: '模型',
      dataIndex: 'model_name',
      width: 180,
      ellipsis: true,
      // 截断后靠原生 title 看全名，比 Tooltip 轻，长列表里不额外挂组件
      render: (name: string) => (name ? <span title={name}>{name}</span> : '—'),
    },
    {
      title: '输入',
      dataIndex: 'prompt_tokens',
      width: 92,
      align: 'right',
      render: (n: number) => formatNumber(n),
    },
    {
      // 缓存读命中量是输入的一部分，不是额外增量，故紧随「输入」并弱化显示
      title: '缓存读取',
      dataIndex: 'cache_tokens',
      width: 92,
      align: 'right',
      render: (n: number) =>
        n ? <Text type="success">{formatNumber(n)}</Text> : <Text type="secondary">—</Text>,
    },
    {
      // 缓存写入与缓存读是两笔独立用量，紧随「缓存读取」便于对照
      title: '缓存创建',
      dataIndex: 'cache_creation_tokens',
      width: 92,
      align: 'right',
      render: (n: number) =>
        n ? <Text type="warning">{formatNumber(n)}</Text> : <Text type="secondary">—</Text>,
    },
    {
      title: '输出',
      dataIndex: 'completion_tokens',
      width: 92,
      align: 'right',
      render: (n: number) => formatNumber(n),
    },
    {
      title: '消费',
      dataIndex: 'quota',
      width: 118,
      align: 'right',
      render: (quota: number) => {
        if (!quota) return <Text type="secondary">—</Text>;
        const amount = display.isTokens ? quota : quota / display.perUnit;
        // 单条扣费金额远小于 1，与主站日志列同用 6 位小数。
        return formatQuota(amount, display.symbol, display.isTokens, 6);
      },
    },
    {
      title: '耗时',
      dataIndex: 'use_time',
      width: 82,
      align: 'right',
      render: (sec: number) => (sec ? `${sec}s` : '—'),
    },
    {
      // 首字仅流式有值（后端已把非流置 0）；与「耗时」并列便于对照
      title: '首字',
      dataIndex: 'frt',
      width: 90,
      align: 'right',
      render: (ms: number, row) =>
        row.is_stream && ms > 0 ? (
          formatMillis(ms)
        ) : (
          <Text type="secondary">—</Text>
        ),
    },
    {
      title: '模式',
      dataIndex: 'is_stream',
      width: 88,
      align: 'center',
      render: (stream: boolean) =>
        stream ? <Tag color="geekblue">流式</Tag> : <Tag>非流</Tag>,
    },
  ];
}

interface Props {
  rows: LogRow[];
  total: number;
  page: number;
  pageSize: number;
  type: number;
  loading: boolean;
  display: QuotaDisplay;
  onPageChange: (page: number, pageSize: number) => void;
  onTypeChange: (type: number) => void;
}

export default function LogTable({
  rows,
  total,
  page,
  pageSize,
  type,
  loading,
  display,
  onPageChange,
  onTypeChange,
}: Props) {
  return (
    <Card
      title="调用日志"
      style={{ marginTop: 16 }}
      extra={
        <Segmented
          size="small"
          value={type}
          options={TYPE_OPTIONS}
          onChange={(v) => onTypeChange(v as number)}
        />
      }
    >
      <Table<LogRow>
        rowKey="id"
        columns={buildColumns(display)}
        dataSource={rows}
        loading={loading}
        size="small"
        /* 11 列定宽合计 1178px，作为横向滚动的触发阈值：
           窄于此滚动，宽于此则由 tableLayout:fixed 把富余宽度按比例
           摊给各列——不留弹性列，免得空间全灌进模型列。 */
        scroll={{ x: 1178 }}
        tableLayout="fixed"
        pagination={{
          current: page,
          pageSize,
          total,
          showSizeChanger: true,
          pageSizeOptions: [20, 50, 100],
          showTotal: (n) => `共 ${formatNumber(n)} 条`,
          onChange: onPageChange,
        }}
      />
    </Card>
  );
}
