import { InfoCircleOutlined, UndoOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Divider,
  Input,
  InputNumber,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { testingI18n } from '../lib/testing-i18n';
import { ModelSelect } from '../components/ModelSelect';
import { fetchAvailModelCatalog, fetchModelCatalog, fetchSettings, saveSettings } from '../lib/api';
import { formatFullTime } from '../lib/format';
import type {
  CatalogTier,
  GroupOverride,
  SettingsOverride,
  SettingsResponse,
  SettingsRevision,
  TierOverride,
} from '../lib/types';
import AvailabilitySection, { type AvailDraft, toAvailDraft } from './settings/AvailabilitySection';
import ManualTestSection from './settings/ManualTestSection';

const { Text, Paragraph } = Typography;

/**
 * 编辑态。与 SettingsResponse 分开是必要的：响应里存的是「生效值」，
 * 而提交要的是「覆盖意图」，两者在"该字段是否被覆盖"这件事上语义不同。
 *
 * 这里统一存生效值，提交时再与 yaml 初值逐项比对、只把不同的那些放进
 * override。这样"把某项改回初值"自然就表现为取消覆盖，不需要额外的
 * 清除按钮。
 */
interface Draft {
  deepCron: string;
  deepEnabled: boolean;
  checkTokenUsage: boolean;
  retentionDays: number;
  publicEnabled: boolean;
  tiers: Record<string, { name: string; cron: string; models: string[] }>;
  /** 可用性段的编辑态。与质量段共用同一次保存——底层是同一份 revision。 */
  avail: AvailDraft;
}

function toDraft(s: SettingsResponse): Draft {
  const tiers: Draft['tiers'] = {};
  for (const t of s.tiers) {
    tiers[t.id] = { name: t.name, cron: t.cron, models: [...t.models] };
  }
  return {
    deepCron: s.schedule.deep_cron,
    deepEnabled: s.schedule.deep_enabled,
    checkTokenUsage: s.schedule.check_token_usage,
    retentionDays: s.schedule.retention_days,
    publicEnabled: s.schedule.public_enabled,
    tiers,
    avail: toAvailDraft(s),
  };
}

/**
 * 把编辑态折算成覆盖请求：逐项与 yaml 初值比对，相同则省略。
 *
 * 省略而非显式提交同值，是为了让 probe.yaml 继续保有话语权——若把等于
 * 初值的项也写进覆盖，以后改 yaml 就会被这条"看起来没改动"的覆盖挡住。
 */
function toOverride(draft: Draft, base: SettingsResponse): SettingsOverride {
  const ov: SettingsOverride = {};
  const sc = base.schedule;

  if (draft.deepCron !== sc.deep_cron_yaml) ov.deep_cron = draft.deepCron;
  if (draft.deepEnabled !== sc.deep_enabled_yaml) ov.deep_enabled = draft.deepEnabled;
  if (draft.checkTokenUsage !== sc.check_token_usage_yaml) {
    ov.check_token_usage = draft.checkTokenUsage;
  }
  if (draft.retentionDays !== sc.retention_days_yaml) ov.retention_days = draft.retentionDays;
  if (draft.publicEnabled !== sc.public_enabled_yaml) ov.public_enabled = draft.publicEnabled;

  const av = base.availability;
  const ad = draft.avail;
  if (ad.enabled !== av.enabled_yaml) ov.avail_enabled = ad.enabled;
  if (ad.cron !== av.cron_yaml) ov.avail_cron = ad.cron;
  if (ad.failThreshold !== av.fail_threshold_yaml) ov.avail_fail_threshold = ad.failThreshold;
  if (ad.recoverThreshold !== av.recover_threshold_yaml) {
    ov.avail_recover_threshold = ad.recoverThreshold;
  }
  if (ad.retentionDays !== av.retention_days_yaml) ov.avail_retention_days = ad.retentionDays;
  if (ad.probeTimeoutSec !== av.probe_timeout_sec_yaml) {
    ov.avail_probe_timeout_sec = ad.probeTimeoutSec;
  }

  const tiers: Record<string, TierOverride> = {};
  for (const t of base.tiers) {
    const d = draft.tiers[t.id];
    if (!d) continue;
    const to: TierOverride = {};
    if (d.name !== t.name_yaml) to.name = d.name;
    if (d.cron !== t.cron_yaml) to.cron = d.cron;
    if (!sameModels(d.models, t.models_yaml)) to.models = d.models;

    if (Object.keys(to).length > 0) tiers[t.id] = to;
  }
  if (Object.keys(tiers).length > 0) ov.tiers = tiers;

  // 可用性的档位节奏改挂 avail_tier_cron。
  const tierCron: Record<string, string> = {};
  for (const t of base.tiers) {
    const cur = draft.avail.tierCron[t.id] ?? '';
    if (cur !== (t.availability_cron_yaml ?? '')) tierCron[t.id] = cur;
  }
  if (Object.keys(tierCron).length > 0) ov.avail_tier_cron = tierCron;

  // 分组的模型清单与停用开关。两项各自与 yaml 初值比对，只提交不同的那些。
  const groups: Record<string, GroupOverride> = {};
  for (const g of base.availability.groups) {
    const d = draft.avail.groups[g.id];
    if (!d) continue;
    const go: GroupOverride = {};
    if (!sameModels(d.models, g.models_yaml)) {
      // 空数组要显式提交：它表示"清空"（该分组不做检测），省略会被
      // 当成"没覆盖"而回落 yaml 初值。
      go.models = d.models;
    }
    // false 同样要显式提交：那是"把 yaml 里停用的线路重新启用"，
    // 省略会回落成 yaml 的 true。
    if (d.disabled !== g.disabled_yaml) go.disabled = d.disabled;
    if (d.testingDisabled !== g.testing_disabled_yaml) go.testing_disabled = d.testingDisabled;
    if (d.publicHidden !== g.public_hidden_yaml) go.public_hidden = d.publicHidden;
    if (!sameModels(d.hiddenModels, g.hidden_models_yaml)) go.hidden_models = d.hiddenModels;
    if (!sameModels(d.excludedModels, g.excluded_models_yaml))
      go.excluded_models = d.excludedModels;

    if (Object.keys(go).length > 0) groups[g.id] = go;
  }
  if (Object.keys(groups).length > 0) ov.avail_groups = groups;

  return ov;
}

/** 顺序敏感：模型顺序决定检测派发顺序，调序也算改动。 */
export function sameModels(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

/**
 * 分段脏标记。
 *
 * 分 tab 之后必须有这个：保存是一次性全量提交，而改动可能躺在另一个
 * 没在看的 tab 里。不在标签上标出来的话，"我明明改了"与"保存按钮亮着
 * 但不知道改了哪"会同时发生。
 */
interface DirtyMap {
  quality: boolean;
  avail: boolean;
  any: boolean;
}

function diffSections(draft: Draft, data: SettingsResponse): DirtyMap {
  const base = toDraft(data);
  // 用 JSON 比对而非逐字段：与整页 dirty 用的是同一套折算结果，
  // 新增字段时不会漏掉一处。
  const eq = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

  const quality =
    !eq(
      [
        draft.deepCron,
        draft.deepEnabled,
        draft.checkTokenUsage,
        draft.retentionDays,
        draft.publicEnabled,
      ],
      [
        base.deepCron,
        base.deepEnabled,
        base.checkTokenUsage,
        base.retentionDays,
        base.publicEnabled,
      ],
    ) ||
    !eq(draft.tiers, base.tiers) ||
    (data.quality_by_group && !eq(draft.avail.groups, base.avail.groups));

  const avail = !eq(draft.avail, base.avail);

  return { quality, avail, any: quality || avail };
}

/** 配置页。仅管理员可见，由 RequireAdmin 守卫。 */
export default function Settings() {
  const [data, setData] = useState<SettingsResponse | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [note, setNote] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  /** 按档位 id 索引的质量侧候选。缺键表示该档候选不可用，退化为手输。 */
  const [catalog, setCatalog] = useState<Record<string, CatalogTier>>({});
  /** 按分组 id 索引的可用性侧候选。两套数据不能混——键空间不同。 */
  const [availCatalog, setAvailCatalog] = useState<Record<string, CatalogTier>>({});
  const [tab, setTab] = useState('quality');
  const qualityByGroup = data?.quality_by_group;

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const s = await fetchSettings();
      setData(s);
      setDraft(toDraft(s));
      setNote('');
    } catch (e) {
      message.error(e instanceof Error ? e.message : '加载配置失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // 候选清单与配置分开加载，且**不进 loading 态**：它要向目标站发 N 个
  // 请求（N = 档位数），挂在 Spin 上会让配置页为一个纯锦上添花的下拉
  // 提示白等几秒。拉不到就保持 undefined，模型框退化为纯手输。
  useEffect(() => {
    if (qualityByGroup === undefined) return;
    let alive = true;
    const index = (r: { tiers: CatalogTier[] }) => {
      const byID: Record<string, CatalogTier> = {};
      for (const t of r.tiers) byID[t.tier_id] = t;
      return byID;
    };
    // 两套候选分别拉：质量侧按档位、可用性侧按分组。任一失败只影响
    // 它自己那一侧的下拉，另一侧照常可用。
    if (!qualityByGroup) {
      fetchModelCatalog()
        .then((r) => alive && setCatalog(index(r)))
        .catch(() => {});
    }
    fetchAvailModelCatalog()
      .then((r) => alive && setAvailCatalog(index(r)))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [qualityByGroup]);

  const override = useMemo(() => (data && draft ? toOverride(draft, data) : null), [data, draft]);

  // 分段脏标记。整页是否有改动取 .any——与分段用同一套折算，
  // 不会出现"保存按钮亮着但没有任何 tab 标脏"的矛盾状态。
  const sectionDirty = useMemo(
    () =>
      data && draft ? diffSections(draft, data) : { quality: false, avail: false, any: false },
    [data, draft],
  );
  const dirty = sectionDirty.any;

  const handleSave = async () => {
    if (!override) return;
    setSaving(true);
    try {
      await saveSettings(override, note.trim());
      message.success('已保存，新节奏即时生效');
      await load();
    } catch (e) {
      // 后端的校验错误已点名具体档位与字段，原样透出比重新包装有用。
      message.error(e instanceof Error ? e.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  if (loading || !data || !draft) {
    return (
      <div className="ccp-page" style={{ display: 'grid', placeItems: 'center', minHeight: 300 }}>
        <Spin />
      </div>
    );
  }

  const patchAvail = (patch: Partial<AvailDraft>) =>
    setDraft((d) => (d ? { ...d, avail: { ...d.avail, ...patch } } : d));

  const patchAvailTierCron = (tierID: string, cron: string) =>
    setDraft((d) =>
      d ? { ...d, avail: { ...d.avail, tierCron: { ...d.avail.tierCron, [tierID]: cron } } } : d,
    );

  const patchAvailGroup = (groupID: string, patch: Partial<AvailDraft['groups'][string]>) =>
    setDraft((d) =>
      d
        ? {
            ...d,
            avail: {
              ...d.avail,
              groups: { ...d.avail.groups, [groupID]: { ...d.avail.groups[groupID], ...patch } },
            },
          }
        : d,
    );

  const patchTier = (id: string, patch: Partial<Draft['tiers'][string]>) =>
    setDraft({ ...draft, tiers: { ...draft.tiers, [id]: { ...draft.tiers[id], ...patch } } });

  return (
    <div className="ccp-page settings-page">
      {/* 操作栏吸顶而非跟随内容：分 tab 缩短了单段长度，但各档位那段
          仍可能长过一屏，保存按钮滚出视野是原本最主要的抱怨。 */}
      <div className="settings-bar">
        <div>
          <h2 style={{ margin: 0, fontSize: 17 }}>检测配置</h2>
          <Text type="secondary" style={{ fontSize: 12 }}>
            改动即时生效，无需重启。档位与 sk 仍只能在 probe.yaml 与环境变量里定义。
          </Text>
        </div>
        <div className="spacer" />
        <Space>
          {/* 改动可能在另一个 tab 里，所以要说清总共改了哪几段 */}
          {dirty && (
            <Text type="warning" style={{ fontSize: 12 }}>
              未保存：
              {[sectionDirty.quality && '质量检测', sectionDirty.avail && '可用性检测']
                .filter(Boolean)
                .join('、')}
            </Text>
          )}
          {dirty && (
            <Button icon={<UndoOutlined />} onClick={() => setDraft(toDraft(data))}>
              放弃改动
            </Button>
          )}
          <Button type="primary" loading={saving} disabled={!dirty} onClick={handleSave}>
            保存
          </Button>
        </Space>
      </div>

      {/* 覆盖失效要最显眼：此时跑的是 yaml 初值，而页面上的改动看着还在。 */}
      {data.override_error && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 14 }}
          message="保存的配置未能生效，当前按 probe.yaml 初值运行"
          description={
            <>
              <Paragraph style={{ marginBottom: 6 }}>{data.override_error}</Paragraph>
              <Text type="secondary" style={{ fontSize: 12 }}>
                通常是 probe.yaml 改动后与已保存的覆盖冲突（例如删掉了被覆盖引用的档位）。
                在此页重新保存一次即可修正。
              </Text>
            </>
          }
        />
      )}

      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          {
            key: 'quality',
            label: <TabLabel text="质量检测" dirty={sectionDirty.quality} />,
            children: (
              <>
                <QualityCards
                  data={data}
                  draft={draft}
                  setDraft={setDraft}
                  catalog={catalog}
                  patchTier={patchTier}
                />
                {data.quality_by_group && (
                  <AvailabilitySection
                    groupsOnly
                    data={data}
                    draft={draft.avail}
                    catalog={availCatalog}
                    onPatch={patchAvail}
                    onPatchTierCron={patchAvailTierCron}
                    onPatchGroup={patchAvailGroup}
                  />
                )}
              </>
            ),
          },
          {
            key: 'avail',
            label: <TabLabel text="可用性检测" dirty={sectionDirty.avail} />,
            children: (
              <AvailabilitySection
                data={data}
                draft={draft.avail}
                catalog={availCatalog}
                onPatch={patchAvail}
                onPatchTierCron={patchAvailTierCron}
                onPatchGroup={patchAvailGroup}
              />
            ),
          },
          {
            // 不走 TabLabel 的 dirty 标记：这个区块的改动立即生效，
            // 没有"未保存"这个状态。
            key: 'manual',
            label: '人工实测',
            children: <ManualTestSection />,
          },
          {
            key: 'history',
            label: '变更记录',
            children: (
              <>
                <Card size="small" title="本次改动备注" style={{ marginBottom: 14 }}>
                  <Input
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                    placeholder="例如：1 档改成每 2 小时，排查夜间掺假"
                    maxLength={200}
                  />
                  <Text type="secondary" style={{ fontSize: 12, marginTop: 6, display: 'block' }}>
                    备注会记进下方的变更时间线。看板上的分数断层常常源自改了节奏或模型清单，
                    写一句能省掉以后的反复排查。
                  </Text>
                </Card>

                <Card size="small" title="变更时间线">
                  <HistoryTable rows={data.history} />
                </Card>
              </>
            ),
          },
        ]}
      />
    </div>
  );
}

/**
 * 页面骨架结束。以下是质量段的两张卡片，拆成独立组件只为把 Tabs 的
 * items 数组保持在可读长度内。
 */
function QualityCards({
  data,
  draft,
  setDraft,
  catalog,
  patchTier,
}: {
  data: SettingsResponse;
  draft: Draft;
  setDraft: (d: Draft) => void;
  catalog: Record<string, CatalogTier>;
  patchTier: (id: string, patch: Partial<Draft['tiers'][string]>) => void;
}) {
  const { t: translate } = useTranslation(undefined, { i18n: testingI18n });
  const sc = data.schedule;
  return (
    <>
      {data.quality_by_group && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 14 }}
          message={translate('Quality groups help')}
        />
      )}
      {/* 这条只关乎质量检测，故放在本 tab 内而非页头：挂在外面会在看
          可用性 tab 时显示一条与当前内容无关的警告。 */}
      {!sc.deep_enabled && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 14 }}
          message="定时检测已停用"
          description="看板上的判定会一直停在最后一次检测，不再更新。公开页是对外的信任背书，长期停用需留意。"
        />
      )}

      <Card
        size="small"
        title="全局节奏"
        style={{ marginBottom: 14 }}
        extra={
          <Text type="secondary" style={{ fontSize: 12 }}>
            {data.revision === 0
              ? '当前全部为 probe.yaml 初值'
              : `当前为第 ${data.revision} 版改动 · ${formatFullTime(data.updated_at)}`}
          </Text>
        }
      >
        <Space direction="vertical" size={14} style={{ width: '100%' }}>
          {/* 放在最前：看配置页的人第一个要确认的是"在探哪个站"，
              而它与可用性检测的目标站是两个不同的站。 */}
          <Field label="目标站" help={translate('Target help')}>
            <Text copyable style={{ fontFamily: 'var(--mono)' }}>
              {data.target_url}
            </Text>
          </Field>

          <Divider style={{ margin: '2px 0' }} />

          <Field label="定时检测" yamlHint={yamlHintBool(sc.deep_enabled_yaml, draft.deepEnabled)}>
            <Switch
              checked={draft.deepEnabled}
              onChange={(v) => setDraft({ ...draft, deepEnabled: v })}
            />
          </Field>

          <Field
            label="兜底节奏"
            help="档位没有自己的节奏时用这个。五段 cron，分 时 日 月 周。"
            yamlHint={yamlHintText(sc.deep_cron_yaml, draft.deepCron)}
          >
            <Input
              value={draft.deepCron}
              onChange={(e) => setDraft({ ...draft, deepCron: e.target.value })}
              placeholder="0 3 * * *"
              style={{ width: 200, fontFamily: 'var(--mono)' }}
            />
          </Field>

          <Field
            label="token 审计"
            help="开启后每次深测多跑一轮请求核对倍率与缓存命中，成本随之上升。"
            yamlHint={yamlHintBool(sc.check_token_usage_yaml, draft.checkTokenUsage)}
          >
            <Switch
              checked={draft.checkTokenUsage}
              onChange={(v) => setDraft({ ...draft, checkTokenUsage: v })}
            />
          </Field>

          <Divider style={{ margin: '2px 0' }} />

          <Field
            label="公开页"
            help="关闭后未登录访客看不到任何检测结果：质量看板、可用性看板与两个嵌入页一律返回 404。管理员登录后不受影响。"
            yamlHint={yamlHintBool(sc.public_enabled_yaml, draft.publicEnabled)}
          >
            <Space>
              <Switch
                checked={draft.publicEnabled}
                onChange={(v) => setDraft({ ...draft, publicEnabled: v })}
              />
              {/* 这个开关此前不生效（只存不读），现在真的会挡住公开端点。
                  误关的后果从"无"变成"客户 iframe 全部白屏"，故要显眼警示。 */}
              {!draft.publicEnabled && (
                <Text type="warning" style={{ fontSize: 12 }}>
                  关闭后所有嵌入页对客户不可见
                </Text>
              )}
            </Space>
          </Field>

          <Field
            label="公开可见天数"
            help="访客只能看到这个窗口内的记录；管理员不受限制。0 为不限制。"
            yamlHint={yamlHintText(String(sc.retention_days_yaml), String(draft.retentionDays))}
          >
            <InputNumber
              min={0}
              max={3650}
              value={draft.retentionDays}
              onChange={(v) => setDraft({ ...draft, retentionDays: v ?? 0 })}
              addonAfter="天"
              style={{ width: 140 }}
            />
          </Field>

          <Field label="并发上限" help="只读。闸门容量在启动时固定，调整需改 probe.yaml 并重启。">
            <Text style={{ fontFamily: 'var(--mono)' }}>{sc.concurrency}</Text>
          </Field>
        </Space>
      </Card>

      <Card size="small" title="各档位" style={{ marginBottom: 14 }}>
        <Space direction="vertical" size={16} style={{ width: '100%' }}>
          {data.tiers.map((t) => {
            const d = draft.tiers[t.id];
            if (!d) return null;
            return (
              <div key={t.id}>
                <Space align="center" style={{ marginBottom: 8 }}>
                  <Tag style={{ fontFamily: 'var(--mono)' }}>{t.id}</Tag>
                  <Input
                    value={d.name}
                    onChange={(e) => patchTier(t.id, { name: e.target.value })}
                    size="small"
                    style={{ width: 160 }}
                  />
                  {t.next_run > 0 ? (
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      下次检测 {formatFullTime(t.next_run)}
                    </Text>
                  ) : (
                    <Text type="warning" style={{ fontSize: 12 }}>
                      当前不会触发
                    </Text>
                  )}
                </Space>

                <Space direction="vertical" size={10} style={{ width: '100%', paddingLeft: 2 }}>
                  <Field
                    label="节奏"
                    help="留空则用上方的兜底节奏。"
                    yamlHint={yamlHintText(t.cron_yaml, d.cron)}
                  >
                    <Space>
                      <Input
                        value={d.cron}
                        onChange={(e) => patchTier(t.id, { cron: e.target.value })}
                        placeholder={`留空 → ${draft.deepCron}`}
                        style={{ width: 200, fontFamily: 'var(--mono)' }}
                      />
                      {!d.cron && (
                        <Text type="secondary" style={{ fontSize: 12 }}>
                          生效 {t.effective_cron}
                        </Text>
                      )}
                    </Space>
                  </Field>

                  {!data.quality_by_group && (
                    <Field
                      label="模型"
                      help="顺序即检测派发顺序。模型名须能定出 provider（如 claude- / gpt- 前缀），否则保存会被拒。"
                      yamlHint={
                        sameModels(d.models, t.models_yaml)
                          ? null
                          : `probe.yaml: ${t.models_yaml.join(', ') || '（空）'}`
                      }
                    >
                      <ModelSelect
                        value={d.models}
                        onChange={(v) => patchTier(t.id, { models: v })}
                        catalog={catalog[t.id]}
                        placeholder="从候选里选，或输入模型名后回车"
                        scope="quality"
                      />
                    </Field>
                  )}
                </Space>
              </div>
            );
          })}
        </Space>
      </Card>
    </>
  );
}

/** tab 标签：带未保存标记。 */
function TabLabel({ text, dirty }: { text: string; dirty: boolean }) {
  return (
    <Space size={6}>
      <span>{text}</span>
      {/* 一个小圆点而非 Badge 数字：这里要表达的是"这段有改动"，
          而不是"有几处改动"——后者数不准反而会让人不敢信。 */}
      {dirty && (
        <span
          aria-label="有未保存改动"
          style={{
            width: 6,
            height: 6,
            borderRadius: '50%',
            background: 'var(--st-mid)',
            display: 'inline-block',
          }}
        />
      )}
    </Space>
  );
}

/** 一行设置项：标签、控件、yaml 初值提示。 */
export function Field({
  label,
  help,
  yamlHint,
  children,
}: {
  label: string;
  help?: string;
  yamlHint?: string | null;
  children: React.ReactNode;
}) {
  return (
    <div style={{ display: 'flex', alignItems: 'flex-start', gap: 12 }}>
      <div style={{ width: 110, flexShrink: 0, paddingTop: 4 }}>
        <Space size={4}>
          <Text style={{ fontSize: 13 }}>{label}</Text>
          {help && (
            <Tooltip title={help}>
              <InfoCircleOutlined style={{ color: 'var(--muted)', fontSize: 12 }} />
            </Tooltip>
          )}
        </Space>
      </div>
      <div style={{ flex: 1, minWidth: 0 }}>
        {children}
        {/* 与初值不同时才提示。恒显会把界面塞满噪音，而这条信息只在
            "我改了 yaml 却没反应"的时刻有用。 */}
        {yamlHint && (
          <Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
            {yamlHint}
          </Text>
        )}
      </div>
    </div>
  );
}

export function yamlHintText(yaml: string, current: string): string | null {
  if (yaml === current) return null;
  return `probe.yaml: ${yaml || '（空）'}`;
}

export function yamlHintBool(yaml: boolean, current: boolean): string | null {
  if (yaml === current) return null;
  return `probe.yaml: ${yaml ? '开' : '关'}`;
}

function HistoryTable({ rows }: { rows: SettingsRevision[] }) {
  const columns: ColumnsType<SettingsRevision> = [
    {
      title: '版本',
      dataIndex: 'id',
      key: 'id',
      width: 80,
      render: (v: number) => <Text style={{ fontFamily: 'var(--mono)' }}>#{v}</Text>,
    },
    {
      title: '时间',
      dataIndex: 'created_at',
      key: 'time',
      width: 180,
      render: (v: number) => formatFullTime(v),
    },
    {
      title: '备注',
      dataIndex: 'note',
      key: 'note',
      render: (v: string) => v || <Text type="secondary">（未填）</Text>,
    },
  ];

  return (
    <Table
      rowKey="id"
      size="small"
      columns={columns}
      dataSource={rows}
      pagination={false}
      locale={{ emptyText: '还没有改动过，当前全部为 probe.yaml 初值' }}
    />
  );
}
