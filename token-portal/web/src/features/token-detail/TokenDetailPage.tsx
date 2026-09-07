import { Alert, App, Button, Skeleton, Tooltip } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { ApiError, fetchTokenDetail } from '../../lib/api';
import { BRAND } from '../../lib/brand';
import { formatNumber, formatTime } from '../../lib/format';
import { useRequiredSession } from '../../lib/session-context';
import { ModelType, TokenStatus, type TokenDetail, type TokenGroup } from '../../lib/types';

const MODEL_TYPE_CN: Record<string, string> = {
  [ModelType.Chat]: '对话',
  [ModelType.Embedding]: '向量',
  [ModelType.Image]: '生图',
};

/** 状态胶囊，与查询页同一套 .tag 描边 */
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

/**
 * 单个分组行：优先级徽标 + 名称 + 倍率 + 描述 + 该分组下的模型胶囊。
 *
 * 优先级取自 groups 数组顺序（后端算好 rank），不是独立的 priority 字段 ——
 * 主站的 groups 数组本身即有序，rank 1 就是首选命中的分组。
 *
 * 倍率紧跟分组名：选分组时它是第一决策依据（0.35x 比 0.6x 便宜）。
 */
function GroupRow({ g }: { g: TokenGroup }) {
  return (
    <div className="grp-row">
      <span className="rank">优先级 {g.rank}</span>
      <div className="body">
        <div className="name">
          {g.name}
          {/* 倍率缺失时不显示占位：分组元信息取不到是上游降级，
              硬写个「—x」会被误读成倍率真的是 0 */}
          {g.ratio !== null && <span className="rate">{g.ratio}x</span>}
          <span className="spacer" />
          <span className="count">{g.models?.length ?? 0} 个模型</span>
        </div>
        {g.description && <div className="desc">{g.description}</div>}
        {(g.models?.length ?? 0) > 0 ? (
          <div className="model-chips">
            {(g.models ?? []).map((m) => (
              <Tooltip
                key={m.name}
                title={`${m.name} · ${MODEL_TYPE_CN[m.type] || m.type}`}
              >
                <span className="model-chip">
                  <span className="nm">{m.name}</span>
                </span>
              </Tooltip>
            ))}
          </div>
        ) : (
          <div className="desc muted">未取到该分组的模型清单</div>
        )}
      </div>
    </div>
  );
}

/**
 * 令牌详情页：这个令牌是什么、能调哪些模型。
 *
 * 与查询页的分工：查询页答「还剩多少、这段时间调得怎样」，本页是完整档案，
 * 不做时间筛选 —— 分组绑定与模型清单都与区间无关。
 */
export default function TokenDetailPage() {
  const { session, onSessionExpired } = useRequiredSession();
  const [data, setData] = useState<TokenDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const { message } = App.useApp();

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setData(await fetchTokenDetail(session));
    } catch (err) {
      // 401 表示令牌已不可用，留在本页只会反复报错，退回登录
      if (err instanceof ApiError && err.status === 401) {
        onSessionExpired(err.message);
        return;
      }
      // 限流时保留已有数据，只轻提示
      if (err instanceof ApiError && err.isRateLimited) {
        message.warning({ content: err.message, key: 'rate-limit' });
        return;
      }
      setError(err instanceof Error ? err.message : '请求失败');
    } finally {
      setLoading(false);
    }
  }, [session, onSessionExpired, message]);

  useEffect(() => {
    void load();
  }, [load]);

  const modelCount = data?.groups?.reduce((n, g) => n + (g.models?.length ?? 0), 0) ?? 0;

  // 后端未启用白名单时曾返回 null（已在 ModelLimitsList 修正为空数组），
  // 这里仍兜一层：类型标注是 string[]，但 TS 拦不住上游给 null，
  // 一旦发生就是整页白屏而非局部降级。
  const modelLimits = data?.model_limits ?? [];

  // 智能路由只对多分组令牌有意义：单分组时无论开关如何，都没有「下一个组」
  // 可切。主站 service/channel_select.go 的多分组分支同样以 >1 为门槛。
  const multiGroup = (data?.groups?.length ?? 0) > 1;

  return (
    <div className="tp-page">
      <div className="page-head">
        <h1 className="page-title">令牌详情</h1>
        <span className="spacer" />
        <Button
          size="small"
          icon={<Icon name="refresh" size="sm" />}
          onClick={() => void load()}
          loading={loading}
        >
          刷新
        </Button>
      </div>

      {error && (
        <Alert
          type="error"
          message={error}
          showIcon
          closable
          onClose={() => setError('')}
          action={
            <Button size="small" type="text" onClick={() => void load()}>
              重试
            </Button>
          }
          style={{ marginBottom: 18 }}
        />
      )}

      {loading || !data ? (
        <section className="card">
          <div className="card-body">
            <Skeleton active paragraph={{ rows: 6 }} />
          </div>
        </section>
      ) : (
        <>
          <section className="card">
            <div className="card-head">
              <span className="card-title">基本信息</span>
            </div>
            <div className="card-body detail-grid">
              <div className="item">
                <span className="k">令牌名称</span>
                <span className="v">{data.token_name || '—'}</span>
              </div>
              <div className="item">
                <span className="k">状态</span>
                <span className="v">{statusTag(data.status, data.status_text)}</span>
              </div>
              <div className="item">
                <span className="k">所属用户</span>
                <span className="v">{data.owner || '—'}</span>
              </div>
              <div className="item">
                <span className="k">所属部门</span>
                <span className="v">{data.dept || '—'}</span>
              </div>
              <div className="item">
                <span className="k">RPM 限制</span>
                <span className="v">
                  {data.rpm_limit > 0 ? formatNumber(data.rpm_limit) : '不限'}
                </span>
              </div>
              <div className="item">
                <span className="k">过期时间</span>
                <span className="v">
                  {data.expired_time === -1 ? '永不过期' : formatTime(data.expired_time)}
                </span>
              </div>
              <div className="item">
                <span className="k">令牌备注</span>
                <span className="v">{data.remark || '—'}</span>
              </div>
              <div className="item">
                <span className="k">创建时间</span>
                <span className="v">{formatTime(data.created_time)}</span>
              </div>
              <div className="item">
                <span className="k">最后使用</span>
                <span className="v">{formatTime(data.accessed_time)}</span>
              </div>
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <span className="card-title">绑定分组与可用模型</span>
              {/* 智能路由两态都要显示：只在开启时挂标签的话，用户分不清是关着
                  还是站点没这功能，而这个开关直接决定失败时会不会换组重试。
                  单分组令牌不显示 —— 开关只作用于多分组（见主站
                  service/channel_select.go 的 len(TokenGroups)>1 分支）。 */}
              {data.auto_route ? (
                <span className="tag">自动路由</span>
              ) : (
                multiGroup &&
                (data.smart_route_enabled ? (
                  <span className="tag up">智能路由已开启</span>
                ) : (
                  <span className="tag degraded">智能路由已关闭</span>
                ))
              )}
              <span className="spacer" />
              {!data.auto_route && (
                <span className="muted" style={{ fontSize: 13 }}>
                  {(data.groups?.length ?? 0)} 个分组 · {modelCount} 个模型
                </span>
              )}
            </div>

            {data.auto_route ? (
              /* auto 分组不走固定的分组列表：由主站按用户当时可用的分组自动
                 择优，列一份静态清单会与实际路由结果不符 */
              <div className="empty">
                <div className="icon">
                  <Icon name="help" />
                </div>
                <div className="txt">
                  该令牌使用自动路由，由平台按当前可用分组择优命中，没有固定的优先级列表。
                  {data.cross_group_retry && ' 已开启跨分组重试。'}
                </div>
              </div>
            ) : (data.groups?.length ?? 0) === 0 ? (
              <div className="empty">
                <div className="icon">
                  <Icon name="inbox" />
                </div>
                <div className="txt">该令牌未绑定分组</div>
              </div>
            ) : (
              <>
                {/* 多分组才提示：开关决定某个分组的渠道全部失败后会不会顺着
                    优先级换组重试，直接影响用户看到的成功率。
                    措辞按主站实到行为写，不照抄原型的「仅在优先级最高的分组内
                    路由」——channel_select.go 里「当前组无该模型可用渠道则跳下
                    一组」两态都执行，锁定发生在找到匹配组之后，说成最高优先级
                    会让人误以为其余分组完全不参与。 */}
                {multiGroup && (
                  <div className={`route-note${data.smart_route_enabled ? ' on' : ''}`}>
                    <Icon name={data.smart_route_enabled ? 'zap' : 'help'} />
                    <span>
                      {data.smart_route_enabled
                        ? '智能路由已开启 —— 命中分组的渠道重试耗尽后，会顺着下方优先级切换到下一个支持该模型的分组。'
                        : '智能路由已关闭 —— 锁定首个支持该模型的分组，该分组渠道重试耗尽即返回错误，不会切换到后续分组。'}
                    </span>
                  </div>
                )}
                <div className="grp-list">
                  {(data.groups ?? []).map((g) => (
                    <GroupRow key={g.name} g={g} />
                  ))}
                </div>
              </>
            )}

            {/* 模型清单来自渠道启用配置，与路由可用性同源。仍留一句说明：
                渠道可能临时故障或被限流，能列出不等于此刻一定调得通。 */}
            {!data.auto_route && (data.groups?.length ?? 0) > 0 && (
              <div
                className="card-body muted"
                style={{ fontSize: 12, borderTop: '1px solid var(--border)' }}
              >
                模型清单按渠道启用配置生成，实际调用还受渠道实时状态影响。
                {modelLimits.length > 0 &&
                  ` 该令牌另设有模型白名单，已按白名单收窄：${modelLimits.join('、')}。`}
              </div>
            )}
          </section>
        </>
      )}

      <div style={{ textAlign: 'center', padding: '28px 0 8px' }}>
        <span className="muted" style={{ fontSize: 12 }}>
          © {new Date().getFullYear()} {BRAND.copyright}
        </span>
      </div>
    </div>
  );
}
