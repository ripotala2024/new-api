import { DeleteOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Collapse,
  Input,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
  message,
} from 'antd';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { testingI18n } from '../../lib/testing-i18n';
import { ModelSelect } from '../../components/ModelSelect';
import { purgeAvailGroup } from '../../lib/api';
import { formatFullTime } from '../../lib/format';
import type { AvailGroupSettings, CatalogTier, SettingsResponse } from '../../lib/types';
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
  /** 按分组 id 的可编辑项：模型清单与停用开关 */
  groups: Record<
    string,
    { models: string[]; disabled: boolean; testingDisabled: boolean; excludedModels: string[]; publicHidden: boolean; hiddenModels: string[] }
  >;
}

export function toAvailDraft(s: SettingsResponse): AvailDraft {
  const tierCron: AvailDraft['tierCron'] = {};
  for (const t of s.tiers) {
    tierCron[t.id] = t.availability_cron;
  }
  const groups: AvailDraft['groups'] = {};
  for (const g of s.availability.groups) {
    groups[g.id] = {
      models: [...g.models],
      disabled: g.disabled,
      testingDisabled: g.testing_disabled,
      excludedModels: [...g.excluded_models],
      publicHidden: g.public_hidden,
      hiddenModels: [...g.hidden_models],
    };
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
  groupsOnly = false,
}: {
  groupsOnly?: boolean;
  data: SettingsResponse;
  draft: AvailDraft;
  /** 候选按**分组**索引：清单要用分组 sk 打可用性站拉 */
  catalog: Record<string, CatalogTier>;
  onPatch: (patch: Partial<AvailDraft>) => void;
  onPatchTierCron: (tierID: string, cron: string) => void;
  onPatchGroup: (groupID: string, patch: Partial<AvailDraft['groups'][string]>) => void;
}) {
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const a = data.availability;

  // 23 条线路按档位筛选。空串表示不筛。
  const [tierFilter, setTierFilter] = useState('');
  const shownGroups = useMemo(
    () => (tierFilter ? a.groups.filter((g) => g.tier === tierFilter) : a.groups),
    [a.groups, tierFilter],
  );
  // 按草稿而非响应计数：开关刚拨过还没保存时，标题上的数字要跟着动，
  // 否则"我明明停了一条"与标题对不上。
  const disabledCount = useMemo(
    () => Object.values(draft.groups).filter((g) => g.disabled).length,
    [draft.groups],
  );

  return (
    <>
      {!groupsOnly && (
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
              <Field label="目标站" help={t('Target help')}>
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
        </>
      )}
      <Card
        size="small"
        title={`各分组的模型清单（${data.availability.groups.length} 条线路${
          disabledCount > 0 ? `，${disabledCount} 条已停用` : ''
        }）`}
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
                  <Text
                    style={{ fontSize: 13 }}
                    // 停用的线路名打删除线：23 条折叠行里，一个标签不足以
                    // 让"这条不在跑了"在扫视中立刻成立。
                    delete={d?.disabled}
                    type={d?.disabled ? 'secondary' : undefined}
                  >
                    {g.name}
                  </Text>
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    {d?.models.length ?? 0} 个模型
                  </Text>
                  {d?.disabled && <Tag>已停用</Tag>}
                  {g.client_profile && <Tag color="processing">CC 专用客户端</Tag>}
                  {/* 停用时不再提"未配置"：清单为空对一条停了的线路无意义，
                      两个警示叠在一起只会让人分不清该修哪个。 */}
                  {d && !d.disabled && d.models.length === 0 && <Tag color="warning">未配置</Tag>}
                </Space>
              ),
              children: !d ? null : (
                <GroupEditor
                  showHistory={!groupsOnly}
                  group={g}
                  draft={d}
                  catalog={catalog[g.id]}
                  onPatch={(patch) => onPatchGroup(g.id, patch)}
                />
              ),
            };
          })}
        />
      </Card>
    </>
  );
}

/**
 * 单条线路的编辑区：停用开关、模型清单、清除历史数据。
 *
 * 拆成组件是因为"清除历史"要自己的 loading 与结果态，而那是本地状态——
 * 挂在父组件上就得按分组 id 索引一张 map。
 */
function GroupEditor({
  showHistory = true,
  group,
  draft,
  catalog,
  onPatch,
}: {
  showHistory?: boolean;
  group: AvailGroupSettings;
  draft: AvailDraft['groups'][string];
  catalog?: CatalogTier;
  onPatch: (
    patch: Partial<AvailDraft['groups'][string]>,
  ) => void;
}) {
  const [purging, setPurging] = useState(false);

  // 启用一个 sk 已回收的分组保存时会被后端拒。提前在开关旁说出来，
  // 省掉"拨开关 → 保存 → 报错 → 不知道去哪补"这一圈。
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const blockedByMissingSK = group.sk_missing && draft.disabled;

  const handlePurge = async () => {
    setPurging(true);
    try {
      const r = await purgeAvailGroup(group.tier, group.id);
      message.success(
        r.deleted > 0 ? `已清除 ${r.deleted} 条探针记录` : '该线路没有历史记录可清除',
      );
    } catch (e) {
      message.error(e instanceof Error ? e.message : '清除失败');
    } finally {
      setPurging(false);
    }
  };

  return (
    <Space direction="vertical" size={10} style={{ width: '100%' }}>
      <Field
        label="启用"
        help="关闭后这条线路不再被探测，客户侧看板也不再显示它；管理员仍能看到它与最后一次结果。模型清单原样保留，随时可以开回来。"
        yamlHint={yamlHintBool(!group.disabled_yaml, !draft.disabled)}
      >
        <Space wrap>
          <Switch checked={!draft.disabled} onChange={(v) => onPatch({ disabled: !v })} />
          {draft.disabled && (
            <Text type="secondary" style={{ fontSize: 12 }}>
              已停用：保存后不再探测，客户看不到这条线路
            </Text>
          )}
          {blockedByMissingSK && (
            <Text type="warning" style={{ fontSize: 12 }}>
              这条线路当前没有 sk，重新启用前需先在环境变量里补回并重启，否则保存会被拒
            </Text>
          )}
        </Space>
      </Field>

      <Field
        label={t('Testing enabled')}
        help={t('Testing help')}
        yamlHint={yamlHintBool(!group.testing_disabled_yaml, !draft.testingDisabled)}
      >
        <Switch
          checked={!draft.testingDisabled}
          onChange={(value) => onPatch({ testingDisabled: !value })}
        />
      </Field>
      <Field label={t('Public visibility')} help={t('Public visibility help')}>
        <Switch
          aria-label={t('Group public visibility')}
          checked={!draft.publicHidden}
          onChange={(value) => onPatch({ publicHidden: !value })}
        />
      </Field>
      <Field
        label="模型"
        help={t('Group models help')}
        yamlHint={
          sameModels(draft.models, group.models_yaml)
            ? null
            : `probe.yaml: ${group.models_yaml.join(', ') || '（空）'}`
        }
      >
        <Space direction="vertical" size={4} style={{ width: '100%' }}>
          <ModelSelect
            value={draft.models}
            onChange={(v) =>
              onPatch({
                models: v,
                excludedModels: draft.excludedModels.filter((model) => v.includes(model)),
                hiddenModels: draft.hiddenModels.filter((model) => v.includes(model)),
              })
            }
            catalog={catalog}
            placeholder="从候选里选或手输；留空则该分组不做可用性检测"
            scope="availability"
          />
          {/* 清空是合法操作，但后果要说清楚——否则运维会以为是 bug。
              停用时不提：那条线路整个不探，清单为不为空都无差别。 */}
          {!draft.disabled && draft.models.length === 0 && (
            <Text type="warning" style={{ fontSize: 12 }}>
              已清空：保存后该分组不再做可用性检测
            </Text>
          )}
          <Text type="secondary" style={{ fontSize: 12 }}>
            归属 {group.tier} · sk 与 client_profile 只能改 probe.yaml
          </Text>
        </Space>
      </Field>

      {draft.models.length > 0 && (
        <Field label={t('Model controls')} help={t('Model controls help')}>
          <div style={{ display: 'grid', gap: 10, width: '100%' }}>
            {draft.models.map((model) => (
              <div key={model} style={{ display: 'flex', gap: 16, alignItems: 'center', flexWrap: 'wrap' }}>
                <Text style={{ fontFamily: 'var(--mono)', flex: '1 1 240px', overflowWrap: 'anywhere' }}>{model}</Text>
                <Space>
                  <Text>{t('Public visibility')}</Text>
                  <Switch
                    aria-label={`${model} ${t('Public visibility')}`}
                    checked={!draft.hiddenModels.includes(model)}
                    disabled={draft.disabled || draft.publicHidden}
                    onChange={(visible) => onPatch({ hiddenModels: visible
                      ? draft.hiddenModels.filter((name) => name !== model)
                      : [...draft.hiddenModels, model] })}
                  />
                </Space>
                <Space>
                  <Text>{t('Testing enabled')}</Text>
                  <Switch
                    aria-label={`${model} ${t('Testing enabled')}`}
                    checked={!draft.excludedModels.includes(model)}
                    disabled={draft.disabled || draft.testingDisabled}
                    onChange={(testing) => onPatch({ excludedModels: testing
                      ? draft.excludedModels.filter((name) => name !== model)
                      : [...draft.excludedModels, model] })}
                  />
                </Space>
              </div>
            ))}
          </div>
        </Field>
      )}

      {showHistory && (
        <Field
          label="历史数据"
          help="删除这条线路的全部探针记录与可用性状态。不可逆，且与上方的开关无关——停用不会删数据，清除也不会停用。"
        >
          <Space wrap>
            {/* 立即生效、不进保存草稿：它是一次数据操作而非配置覆盖，
              混进"保存"按钮会让一次误点的撤销路径变成"别点保存"，
              而那在拨过其他开关之后是做不到的。 */}
            <Popconfirm
              title="清除这条线路的历史数据？"
              description={`${group.name} 的全部探针记录与可用性状态将被删除，不可恢复。此操作立即生效，不需要点保存。`}
              okText="确认清除"
              okButtonProps={{ danger: true }}
              cancelText="取消"
              onConfirm={() => void handlePurge()}
            >
              <Button danger size="small" icon={<DeleteOutlined />} loading={purging}>
                清除历史数据
              </Button>
            </Popconfirm>
            <Text type="secondary" style={{ fontSize: 12 }}>
              立即生效，与保存无关
            </Text>
          </Space>
        </Field>
      )}
    </Space>
  );
}
