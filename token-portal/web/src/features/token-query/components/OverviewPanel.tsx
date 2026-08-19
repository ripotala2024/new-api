import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ThunderboltOutlined,
  WalletOutlined,
} from '@ant-design/icons';
import { Alert, Card, Col, Descriptions, Row, Skeleton, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';
import {
  formatMillis,
  formatNumber,
  formatQuota,
  formatSeconds,
  formatSuccessRate,
  formatTime,
} from '../../../lib/format';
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
 *
 * extra 与主数字同行右对齐（如成功率），避免再起一行把卡片撑高、四卡不齐。
 */
function MetricCard({
  icon,
  label,
  value,
  accent = false,
  suffix,
  extra,
}: {
  icon: ReactNode;
  label: string;
  value: string;
  accent?: boolean;
  /** 标注该指标的取值范围（受筛选影响的卡片才传） */
  suffix?: string;
  /** 主数字同行右侧附属信息（成功率等） */
  extra?: ReactNode;
}) {
  return (
    <Card styles={{ body: { padding: '18px 20px' } }} style={{ height: '100%' }}>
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
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 12,
          // 预留「成功率 + 大号百分比」两行高度，四卡等高
          minHeight: 40,
        }}
      >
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
            minWidth: 0,
          }}
        >
          {value}
        </div>
        {extra}
      </div>
    </Card>
  );
}

/** 成功率色阶：高绿、中黄、低红；用浅绿底 pill，比裸字更整齐 */
function successRateTone(success?: number, total?: number): {
  color: string;
  background: string;
  borderColor: string;
} {
  if (success === undefined || total === undefined || total <= 0) {
    return { color: '#8c8c8c', background: '#f5f5f5', borderColor: '#ebebeb' };
  }
  const rate = (success / total) * 100;
  if (rate >= 99) {
    return { color: '#15803d', background: '#dcfce7', borderColor: '#bbf7d0' };
  }
  if (rate >= 95) {
    return { color: '#16a34a', background: '#f0fdf4', borderColor: '#bbf7d0' };
  }
  if (rate >= 90) {
    return { color: '#a16207', background: '#fefce8', borderColor: '#fde68a' };
  }
  return { color: '#b91c1c', background: '#fef2f2', borderColor: '#fecaca' };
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
  const successRateText = formatSuccessRate(data.success_count, data.request_count);
  const rateTone = successRateTone(data.success_count, data.request_count);

  return (
    <>
      <Row gutter={[16, 16]} align="stretch">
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
          {/* 成功率右对齐双行：小标签 + 接近主数字字号的加粗百分比 */}
          <MetricCard
            icon={<CheckCircleOutlined />}
            label="请求次数"
            value={statsMissing ? '—' : formatNumber(data.request_count)}
            suffix={rangeLabel}
            extra={
              !statsMissing && successRateText !== '—' ? (
                <div
                  title="请求成功率"
                  style={{
                    flexShrink: 0,
                    textAlign: 'right',
                    lineHeight: 1.15,
                  }}
                >
                  <div
                    style={{
                      fontSize: 11,
                      color: '#8c8c8c',
                      marginBottom: 2,
                      letterSpacing: '0.02em',
                    }}
                  >
                    成功率
                  </div>
                  <div
                    style={{
                      fontSize: 22,
                      fontWeight: 800,
                      fontVariantNumeric: 'tabular-nums',
                      letterSpacing: '-0.03em',
                      color: rateTone.color,
                      textShadow:
                        (data.success_count ?? 0) / (data.request_count || 1) >= 0.99
                          ? '0 0 12px rgba(22,163,74,.25)'
                          : undefined,
                    }}
                  >
                    {successRateText}
                  </div>
                </div>
              ) : undefined
            }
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
          <Descriptions.Item label="所属用户">{data.owner || '—'}</Descriptions.Item>
          <Descriptions.Item label="所属部门">{data.dept || '—'}</Descriptions.Item>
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
              <Descriptions.Item label="平均耗时">
                {formatSeconds(data.use_time_avg)}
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
