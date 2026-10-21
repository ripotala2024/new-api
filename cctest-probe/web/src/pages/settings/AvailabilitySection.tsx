import { Alert, Card, Collapse, Input, InputNumber, Select, Space, Switch, Tag, Typography } from 'antd';
import { useMemo, useState } from 'react';
import { ModelSelect } from '../../components/ModelSelect';
import { formatFullTime } from '../../lib/format';
import type { CatalogTier, SettingsResponse } from '../../lib/types';
import { Field, sameModels, yamlHintBool, yamlHintText } from '../Settings';

const { Text } = Typography;

/**
 * 可用性编辑态。与质量段分开是因为两者的字段完全不重叠，
 * 但**共用同一个保存动作**——底层是同一份 override revision，
 * 拆成两个保存按钮会互相覆盖。
 */
export interface AvailDraft {
  enabled: boolean;
  cron: string;
  probeTimeoutSec: number;
  failThreshold: number;
  recoverThreshold: number;
  retentionDays: number;
  /** 按档位的节奏覆盖。空串表示回落全局 cron */
  tierCron: Record<string, string>;
  /** 按分组 id 的模型清单。只有清单可编辑 */
  groups: Record<string, { models: string[] }>;
}

export function toAvailDraft(s: SettingsResponse): AvailDraft {
  const tierCron: AvailDraft['tierCron'] = {};
  for (const t of s.tiers) {
    tierCron[t.id] = t.availability_cron;
  }
  const groups: AvailDraft['groups'] = {};
  for (const g of s.availability.groups) {
    groups[g.id] = { models: [...g.models] };
  }
  return {
    enabled: s.availability.enabled,
    cron: s.availability.cron,
    probeTimeoutSec: s.availability.probe_timeout_sec,
    failThreshold: s.availability.fail_threshold,
    recoverThreshold: s.availability.recover_threshold,
    retentionDays: s.availability.retention_days,
    tierCron,
    groups,
  };
}

export default function AvailabilitySection({
  data,
  draft,
  catalog,
  onPatch,
  onPatchTierCron,
  onPatchGroup,
}: {
  data: SettingsResponse;
  draft: AvailDraft;
  /** 候选按**分组**索引：清单要用分组 sk 打可用性站拉 */
  catalog: Record<string, CatalogTier>;
  onPatch: (patch: Partial<AvailDraft>) => void;
  onPatchTierCron: (tierID: string, cron: string) => void;
  onPatchGroup: (groupID: string, patch: Partial<AvailDraft['groups'][string]>) => void;
}) {
  const a = data.availability;

  // 23 条线路按档位筛选。空串表示不筛。
  const [tierFilter, setTierFilter] = useState('');
  const shownGroups = useMemo(
    () => (tierFilter ? a.groups.filter((g) => g.tier === tierFilter) : a.groups),
    [a.groups, tierFilter],
  );

  return (
    <>
      <Card size="small" title="可用性检测" style={{ marginBottom: 14 }}>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 14 }}
          message="与质量检测相互独立"
          description={
            '可用性检测自己直连目标站发最小请求，不经 cctest、不花 credit，' +
            '故可以跑在分钟级。它只回答「此刻通不通」，不判断模型是否被换。' +
            '探针仍会真实打到目标站，计入该档位令牌的额度与主站消费日志。'
          }
        />

        <Space direction="vertical" size={10} style={{ width: '100%' }}>
          {/* 放在最前：它与质量检测的目标站是两个不同的站，不写出来没人
              能从页面上分辨自己在看哪个站的可用率。 */}
          <Field
            label="目标站"
            help="只读。可用性探针直连这个站，与上方质量检测的目标站是两个不同的站。换站要重新装配探针，只能改 probe.yaml 的 availability.base_url 并重启。"
          >
            <Text copyable style={{ fontFamily: 'var(--mono)' }}>
              {a.base_url}
            </Text>
          </Field>

          <Field
            label="启用"
            help="关闭后不再发起任何探针，看板上的状态停在最后一次结果。"
            yamlHint={yamlHintBool(a.enabled_yaml, draft.enabled)}
          >
            <Switch checked={draft.enabled} onChange={(v) => onPatch({ enabled: v })} />
          </Field>

          <Field
            label="兜底节奏"
            help="没写自身节奏的档位用这个。分钟级 cron，5 字段。"
            yamlHint={yamlHintText(a.cron_yaml, draft.cron)}
          >
            <Input
              value={draft.cron}
              onChange={(e) => onPatch({ cron: e.target.value })}
              style={{ width: 200, fontFamily: 'var(--mono)' }}
            />
          </Field>

          <Field
            label="探针超时"
            help="单次请求的超时秒数。必须小于探测间隔，否则上一轮未回下一轮已到，保存会被拒。"
            yamlHint={
              a.probe_timeout_sec_yaml === draft.probeTimeoutSec
                ? null
                : `probe.yaml: ${a.probe_timeout_sec_yaml} 秒`
            }
          >
            <InputNumber
              min={1}
              max={600}
              value={draft.probeTimeoutSec}
              onChange={(v) => onPatch({ probeTimeoutSec: v ?? 1 })}
              addonAfter="秒"
              style={{ width: 140 }}
            />
          </Field>

          <Field
            label="故障阈值"
            help="连续失败多少次才判故障。取 1 会让看板因单次抖动频闪。"
            yamlHint={
              a.fail_threshold_yaml === draft.failThreshold
                ? null
                : `probe.yaml: ${a.fail_threshold_yaml}`
            }
          >
            <InputNumber
              min={1}
              max={10}
              value={draft.failThreshold}
              onChange={(v) => onPatch({ failThreshold: v ?? 1 })}
              addonAfter="次"
              style={{ width: 140 }}
            />
          </Field>

          <Field
            label="恢复阈值"
            help="连续成功多少次才判恢复。手工探针也计入，取 1 的话排障时手点一次碰巧成功就会把故障洗成正常。"
            yamlHint={
              a.recover_threshold_yaml === draft.recoverThreshold
                ? null
                : `probe.yaml: ${a.recover_threshold_yaml}`
            }
          >
            <InputNumber
              min={1}
              max={10}
              value={draft.recoverThreshold}
              onChange={(v) => onPatch({ recoverThreshold: v ?? 1 })}
              addonAfter="次"
              style={{ width: 140 }}
            />
          </Field>

          <Field
            label="保留天数"
            help="探针明细的保留天数，到期真删。0 表示不清理。注意这与上方「公开页回溯」不是一回事，后者不删数据。"
            yamlHint={
              a.retention_days_yaml === draft.retentionDays
                ? null
                : `probe.yaml: ${a.retention_days_yaml} 天`
            }
          >
            <Space>
              <InputNumber
                min={0}
                max={3650}
                value={draft.retentionDays}
                onChange={(v) => onPatch({ retentionDays: v ?? 0 })}
                addonAfter="天"
                style={{ width: 140 }}
              />
              {draft.retentionDays === 0 && (
                <Text type="warning" style={{ fontSize: 12 }}>
                  不清理，库会一直增长
                </Text>
              )}
            </Space>
          </Field>

          <Field label="并发" help="只读。并发闸门是固定容量的通道，热改要换实现。">
            <Text type="secondary" style={{ fontFamily: 'var(--mono)' }}>
              {a.concurrency}
            </Text>
          </Field>
        </Space>
      </Card>

      <Card size="small" title="各档位节奏" style={{ marginBottom: 14 }}>
        <Space direction="vertical" size={12} style={{ width: '100%' }}>
          {data.tiers.map((t) => (
            <Field
              key={t.id}
              label={t.name}
              help="留空则用上方的兜底节奏。分组不单独配节奏——分组是渠道边界而非运营粒度。"
              yamlHint={yamlHintText(t.availability_cron_yaml, draft.tierCron[t.id] ?? '')}
            >
              <Space wrap>
                <Input
                  value={draft.tierCron[t.id] ?? ''}
                  onChange={(e) => onPatchTierCron(t.id, e.target.value)}
                  placeholder={`留空 → ${draft.cron}`}
                  style={{ width: 200, fontFamily: 'var(--mono)' }}
                />
                {!draft.tierCron[t.id] && (
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    生效 {t.effective_availability_cron}
                  </Text>
                )}
                {/* 0 表示永不触发。必须说出来：改坏了节奏或关掉开关之后，
                    页面上仍挂着旧状态是最坏的失效模式。 */}
                {t.avail_next_run > 0 ? (
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    下次探测 {formatFullTime(t.avail_next_run)}
                  </Text>
                ) : (
                  <Text type="warning" style={{ fontSize: 12 }}>
                    当前不会触发
                  </Text>
                )}
              </Space>
            </Field>
          ))}
        </Space>
      </Card>

      <Card
        size="small"
        title={`各分组的模型清单（${data.availability.groups.length} 条线路）`}
        style={{ marginBottom: 14 }}
        extra={
          <Space size={8}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              按档位筛选
            </Text>
            <Select
              size="small"
              value={tierFilter}
              onChange={setTierFilter}
              style={{ width: 120 }}
              options={[
                { value: '', label: '全部' },
                ...data.tiers.map((t) => ({ value: t.id, label: t.name })),
              ]}
            />
          </Space>
        }
      >
        {/* 23 个分组必须折叠并可筛选，否则配置页又会变成滚不到底的形状。 */}
        <Collapse
          items={shownGroups.map((g) => {
            const d = draft.groups[g.id];
            return {
              key: g.id,
              label: (
                <Space size={8} wrap>
                  <Tag style={{ fontFamily: 'var(--mono)' }}>{g.id}</Tag>
                  <Text style={{ fontSize: 13 }}>{g.name}</Text>
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    {d?.models.length ?? 0} 个模型
                  </Text>
                  {g.client_profile && <Tag color="processing">CC 专用客户端</Tag>}
                  {d && d.models.length === 0 && <Tag color="warning">未配置</Tag>}
                </Space>
              ),
              children: !d ? null : (
                <Field
                  label="模型"
                  help="清空表示该分组不做可用性检测（与质量清单不同，那边清空会被拒）。清单必须与该分组实际供应的模型一致，否则会得到成因为配置错误的持续故障。"
                  yamlHint={
                    sameModels(d.models, g.models_yaml)
                      ? null
                      : `probe.yaml: ${g.models_yaml.join(', ') || '（空）'}`
                  }
                >
                  <Space direction="vertical" size={4} style={{ width: '100%' }}>
                    <ModelSelect
                      value={d.models}
                      onChange={(v) => onPatchGroup(g.id, { models: v })}
                      catalog={catalog[g.id]}
                      placeholder="从候选里选或手输；留空则该分组不做可用性检测"
                      scope="availability"
                    />
                    {/* 清空是合法操作，但后果要说清楚——否则运维会以为是 bug */}
                    {d.models.length === 0 && (
                      <Text type="warning" style={{ fontSize: 12 }}>
                        已清空：保存后该分组不再做可用性检测
                      </Text>
                    )}
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      归属 {g.tier} · sk 与 client_profile 只能改 probe.yaml
                    </Text>
                  </Space>
                </Field>
              ),
            };
          })}
        />
      </Card>
    </>
  );
}
