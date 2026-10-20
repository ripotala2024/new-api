import { InfoCircleOutlined, UndoOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Divider,
  Input,
  InputNumber,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { fetchSettings, saveSettings } from '../lib/api';
import { formatFullTime } from '../lib/format';
import type {
  SettingsOverride,
  SettingsResponse,
  SettingsRevision,
  TierOverride,
} from '../lib/types';
import AvailabilitySection, { type AvailDraft, toAvailDraft } from './settings/AvailabilitySection';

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

    const da = draft.avail.tiers[t.id];
    if (da) {
      if (!sameModels(da.models, t.availability_models_yaml)) {
        // 空数组要显式提交：它表示"清空"，省略会被当成"没覆盖"而回落 yaml。
        to.availability_models = da.models;
      }
      if (da.cron !== t.availability_cron_yaml) to.availability_cron = da.cron;
    }
    if (Object.keys(to).length > 0) tiers[t.id] = to;
  }
  if (Object.keys(tiers).length > 0) ov.tiers = tiers;

  return ov;
}

/** 顺序敏感：模型顺序决定检测派发顺序，调序也算改动。 */
export function sameModels(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

/** 配置页。仅管理员可见，由 RequireAdmin 守卫。 */
export default function Settings() {
  const [data, setData] = useState<SettingsResponse | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [note, setNote] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);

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

  const override = useMemo(
    () => (data && draft ? toOverride(draft, data) : null),
    [data, draft],
  );

  // 有没有改动，直接看折算出的覆盖是否与当前生效的那份一致。
  // 这比逐字段比 draft 可靠：两者用的是同一套折算逻辑。
  const dirty = useMemo(() => {
    if (!data || !draft) return false;
    const current = toDraft(data);
    return JSON.stringify(draft) !== JSON.stringify(current);
  }, [data, draft]);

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

  const sc = data.schedule;
  const patchAvail = (patch: Partial<AvailDraft>) =>
    setDraft((d) => (d ? { ...d, avail: { ...d.avail, ...patch } } : d));

  const patchAvailTier = (id: string, patch: Partial<AvailDraft['tiers'][string]>) =>
    setDraft((d) =>
      d
        ? {
            ...d,
            avail: {
              ...d.avail,
              tiers: { ...d.avail.tiers, [id]: { ...d.avail.tiers[id], ...patch } },
            },
          }
        : d,
    );

  const patchTier = (id: string, patch: Partial<Draft['tiers'][string]>) =>
    setDraft({ ...draft, tiers: { ...draft.tiers, [id]: { ...draft.tiers[id], ...patch } } });

  return (
    <div className="ccp-page">
      <div className="page-head">
        <div>
          <h2 style={{ margin: 0, fontSize: 17 }}>检测配置</h2>
          <Text type="secondary" style={{ fontSize: 12 }}>
            改动即时生效，无需重启。档位与 sk 仍只能在 probe.yaml 与环境变量里定义。
          </Text>
        </div>
        <Space>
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

                  <Field
                    label="模型"
                    help="顺序即检测派发顺序。模型名须能定出 provider（如 claude- / gpt- 前缀），否则保存会被拒。"
                    yamlHint={
                      sameModels(d.models, t.models_yaml)
                        ? null
                        : `probe.yaml: ${t.models_yaml.join(', ') || '（空）'}`
                    }
                  >
                    <Select
                      mode="tags"
                      value={d.models}
                      onChange={(v: string[]) => patchTier(t.id, { models: v })}
                      placeholder="输入模型名后回车"
                      style={{ width: '100%', maxWidth: 560 }}
                      tokenSeparators={[',', ' ']}
                    />
                  </Field>
                </Space>
              </div>
            );
          })}
        </Space>
      </Card>

      <AvailabilitySection
        data={data}
        draft={draft.avail}
        onPatch={patchAvail}
        onPatchTier={patchAvailTier}
      />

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
    </div>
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
