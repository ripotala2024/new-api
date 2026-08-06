import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ThunderboltOutlined,
  WalletOutlined,
} from '@ant-design/icons';
import { Alert, Card, Col, Descriptions, Row, Skeleton, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';
import { formatMillis, formatNumber, formatQuota, formatSeconds, formatTime } from '../../../lib/format';
import { BRAND_COLORS } from '../../../lib/brand';
import { TokenStatus, type Overview } from '../../../lib/types';

const { Text } = Typography;

interface Props {
  data: Overview | null;
  loading: boolean;
  error: string;
  /** 当前筛选区间的描述，标注在受其影响的卡片上 */
  rangeLabel: string;
}

/**
 * 指标卡。图标放在标题行而非 antd Statistic 的 prefix ——
 * prefix 会把图标紧贴数值首字符，与货币符号挤成一团难以辨认。
 */
function MetricCard({
  icon,
  label,
  value,
  accent = false,
  suffix,
}: {
  icon: ReactNode;
  label: string;
  value: string;
  accent?: boolean;
  /** 标注该指标的取值范围（受筛选影响的卡片才传） */
  suffix?: string;
}) {
  return (
    <Card styles={{ body: { padding: '18px 20px' } }}>
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 6,
          marginBottom: 10,
          color: '#8c8c8c',
          fontSize: 13,
        }}
      >
        <span style={{ fontSize: 14 }}>{icon}</span>
        {label}
        {suffix && (
          <Tag
            style={{
              marginInlineEnd: 0,
              fontSize: 11,
              lineHeight: '16px',
              padding: '0 5px',
              color: '#8c8c8c',
              background: '#f5f5f5',
              borderColor: '#ebebeb',
            }}
          >
            {suffix}
          </Tag>
        )}
      </div>
      <div
        style={{
          fontSize: 24,
          fontWeight: 600,
          lineHeight: 1.2,
          fontVariantNumeric: 'tabular-nums',
          color: accent ? BRAND_COLORS.primary : '#1f1f1f',
          whiteSpace: 'nowrap',
          overflow: 'hidden',
          textOverflow: 'ellipsis',
        }}
      >
        {value}
      </div>
    </Card>
  );
}

function statusTag(status: number, text: string) {
  const color =
    status === TokenStatus.Enabled
      ? 'success'
      : status === TokenStatus.Exhausted
        ? 'warning'
        : 'error';
  const icon = status === TokenStatus.Enabled ? <CheckCircleOutlined /> : <CloseCircleOutlined />;
  return (
    <Tag color={color} icon={icon}>
      {text}
    </Tag>
  );
}

export default function OverviewPanel({ data, loading, error, rangeLabel }: Props) {
  if (error) {
    return <Alert type="error" message="概览加载失败" description={error} showIcon />;
  }
  if (loading || !data) {
    return (
      <Card>
        <Skeleton active paragraph={{ rows: 4 }} />
      </Card>
    );
  }

  const { symbol, is_tokens: isTokens } = data;
  // 统计整组来自 /api/log/stat，上游失败时后端会省略这些字段。
  const statsMissing = data.request_count === undefined;

  return (
    <>
      <Row gutter={[16, 16]}>
        <Col xs={24} sm={12} lg={6}>
          <MetricCard
            icon={<WalletOutlined />}
            label="剩余额度"
            value={data.unlimited ? '无限' : formatQuota(data.remain, symbol, isTokens)}
            accent
          />
        </Col>
        <Col xs={24} sm={12} lg={6}>
          {/* 区间消耗而非累计已用额度：它随时间筛选变化，与旁边的请求次数同口径。
              累计值移到下方详情表，避免两个「已用」并列引起误读。 */}
          <MetricCard
            icon={<ThunderboltOutlined />}
            label="消耗"
            value={statsMissing ? '—' : formatQuota(data.consumed, symbol, isTokens)}
            suffix={rangeLabel}
          />
        </Col>
        <Col xs={24} sm={12} lg={6}>
          <MetricCard
            icon={<CheckCircleOutlined />}
            label="请求次数"
            value={statsMissing ? '—' : formatNumber(data.request_count)}
            suffix={rangeLabel}
          />
        </Col>
        <Col xs={24} sm={12} lg={6}>
          <MetricCard
            icon={<ClockCircleOutlined />}
            label="平均耗时"
            value={statsMissing ? '—' : formatSeconds(data.use_time_avg)}
            suffix={rangeLabel}
          />
        </Col>
      </Row>

      {statsMissing && (
        <Alert
          type="warning"
          message="调用统计暂不可用，站点统计接口未返回数据。额度信息不受影响。"
          showIcon
          style={{ marginTop: 16 }}
        />
      )}

      <Card
        title="令牌详情"
        style={{ marginTop: 16 }}
        styles={{ header: { minHeight: 48 } }}
      >
        {/* 不展示所属站点：用户只关心自己的令牌，站点归属属于运维视角 */}
        <Descriptions column={{ xs: 1, sm: 2, lg: 3 }} size="small" colon={false}>
          <Descriptions.Item label="令牌名">
            <Text strong>{data.token_name || '—'}</Text>
          </Descriptions.Item>
          <Descriptions.Item label="状态">
            {statusTag(data.status, data.status_text)}
          </Descriptions.Item>
          <Descriptions.Item label="分组">{data.group || '—'}</Descriptions.Item>
          <Descriptions.Item label="累计已用">
            {formatQuota(data.used, symbol, isTokens)}
          </Descriptions.Item>
          <Descriptions.Item label="RPM 限制">
            {data.rpm_limit > 0 ? formatNumber(data.rpm_limit) : '不限'}
          </Descriptions.Item>
          <Descriptions.Item label="过期时间">
            {data.expired_time === -1 ? '永不过期' : formatTime(data.expired_time)}
          </Descriptions.Item>
          <Descriptions.Item label="最后使用">{formatTime(data.accessed_time)}</Descriptions.Item>
          <Descriptions.Item label="创建时间">{formatTime(data.created_time)}</Descriptions.Item>
          {!statsMissing && (
            <>
              <Descriptions.Item label="成功 / 失败">
                <Text>{formatNumber(data.success_count)}</Text>
                <Text type="secondary"> / </Text>
                <Text type={data.failed_count ? 'danger' : undefined}>
                  {formatNumber(data.failed_count)}
                </Text>
              </Descriptions.Item>
              <Descriptions.Item label="P95 耗时">
                {formatSeconds(data.use_time_p95)}
              </Descriptions.Item>
              <Descriptions.Item label="平均首字">{formatMillis(data.frt_avg)}</Descriptions.Item>
            </>
          )}
          {data.remark && (
            <Descriptions.Item label="备注">{data.remark}</Descriptions.Item>
          )}
        </Descriptions>
      </Card>
    </>
  );
}
