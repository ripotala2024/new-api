import { Alert, Card, Skeleton } from 'antd';
import type { ReactNode } from 'react';
import { Icon, IconBox, type IconName } from '../../../components/Icon';
import {
  formatMillis,
  formatNumber,
  formatQuota,
  formatSeconds,
} from '../../../lib/format';
import { TokenStatus, type Overview } from '../../../lib/types';

interface Props {
  data: Overview | null;
  loading: boolean;
  error: string;
  /** 当前筛选区间的描述，标注在受其影响的卡片上 */
  rangeLabel: string;
}

/**
 * 卡内小标题：图标 + 标题 + 口径标签。
 * 口径标签属于整张卡而非某一行 —— 卡内各行共用同一个时间范围。
 */
function CardCap({
  icon,
  title,
  range,
  extra,
}: {
  icon: IconName;
  title: string;
  range?: string;
  extra?: ReactNode;
}) {
  return (
    <div className="tk-cap">
      <IconBox name={icon} size="sm" />
      <span className="t">{title}</span>
      {range && <span className="tag">{range}</span>}
      <span className="spacer" />
      {extra}
    </div>
  );
}

/** 卡内一行指标：图标 + 标签 + 右侧值。text 用于身份类字段（不与数字同重量）。 */
function StatRow({
  icon,
  label,
  children,
  variant,
}: {
  icon: IconName;
  label: string;
  children: ReactNode;
  variant?: 'brand' | 'text';
}) {
  return (
    <div className="stat-row">
      <span className="lb">
        <Icon name={icon} size="sm" />
        {label}
      </span>
      <span className={`val${variant ? ` ${variant}` : ''}`}>{children}</span>
    </div>
  );
}

/** 状态胶囊。用原型的 .tag 而非 antd Tag，与卡内其余自绘块同一套描边。 */
function statusTag(status: number, text: string) {
  const tone =
    status === TokenStatus.Enabled
      ? 'up'
      : status === TokenStatus.Exhausted
        ? 'degraded'
        : 'down';
  return (
    <span className={`tag ${tone}`}>
      {status === TokenStatus.Enabled ? '✓' : '✕'} {text}
    </span>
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
  const statsMissing = data.request_count === undefined;

  return (
    <>
      <div className="token-layout">
        <div className="col-left">
          <section className="card">
            <div className="tk-name">
              <IconBox name="key" />
              <span className="txt">
                <span className="k">令牌名称</span>
                <span className="v" title={data.token_name || undefined}>
                  {data.token_name || '—'}
                </span>
              </span>
            </div>
            <div className="tk-fields">
              <div className="tk-f">
                <span className="k">状态</span>
                <span className="v">{statusTag(data.status, data.status_text)}</span>
              </div>
              <div className="tk-f">
                <span className="k">所属用户</span>
                <span className="v" title={data.owner || undefined}>
                  {data.owner || '—'}
                </span>
              </div>
              <div className="tk-f">
                <span className="k">所属部门</span>
                <span className="v" title={data.dept || undefined}>
                  {data.dept || '—'}
                </span>
              </div>
            </div>
          </section>

          <section className="card">
            <div className="money-card lead">
              <div className="mc-head">
                <IconBox name="wallet" size="sm" />
                <span className="t">剩余额度</span>
                <span className="spacer" />
              </div>
              <div className="mc-body">
                <div className="mc-val">
                  {data.unlimited ? (
                    '无限'
                  ) : (
                    <span className={data.remain <= 0 ? 'zero' : undefined}>
                      {formatQuota(data.remain, symbol, isTokens)}
                    </span>
                  )}
                </div>
                <div className="mc-sub">
                  <span className="k">累计已消耗</span>
                  <span className="v">{formatQuota(data.used, symbol, isTokens)}</span>
                </div>
              </div>
            </div>
          </section>
        </div>

        <section className="card">
          <CardCap icon="activity" title="调用质量" range={rangeLabel} />
          <div className="stat-list">
            <StatRow icon="wallet" label="消耗">
              {statsMissing ? '—' : formatQuota(data.consumed, symbol, isTokens)}
            </StatRow>
            <StatRow icon="zap" label="请求次数">
              {statsMissing ? '—' : formatNumber(data.request_count)}
            </StatRow>
            <StatRow icon="check" label="成功 / 失败">
              {statsMissing ? (
                '—'
              ) : (
                <>
                  <span className="ok">{formatNumber(data.success_count)}</span>
                  <span className="sep">/</span>
                  <span className={data.failed_count ? 'bad' : 'zero'}>
                    {formatNumber(data.failed_count)}
                  </span>
                </>
              )}
            </StatRow>
            <StatRow icon="clock" label="平均耗时">
              {statsMissing ? '—' : formatSeconds(data.use_time_avg)}
            </StatRow>
            <StatRow icon="timer" label="平均首字">
              {statsMissing ? '—' : formatMillis(data.frt_avg)}
            </StatRow>
          </div>
        </section>
      </div>

      {statsMissing && (
        <Alert
          type="warning"
          message="调用统计暂不可用，站点统计接口未返回数据。额度信息不受影响。"
          showIcon
          style={{ marginBottom: 18 }}
        />
      )}
    </>
  );
}
