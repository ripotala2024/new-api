import { PlusOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Empty,
  Modal,
  Popconfirm,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import ManualTestForm from '../../components/ManualTestForm';
import {
  deleteManualTest,
  fetchConfig,
  fetchManualTests,
  saveManualTest,
} from '../../lib/api';
import { formatFullTime } from '../../lib/format';
import { testingI18n } from '../../lib/testing-i18n';
import type { ManualTestRow, ManualTestView, TierView } from '../../lib/types';

/** 正在编辑的组合。current 为空表示新建。 */
type Editing = { tier: string; model: string; current?: ManualTestView };

/**
 * Settings 的人工实测总览。
 *
 * 只列已配置的条目：按现有 probe.yaml 的规模，组合数是几百个，
 * 全列出来会把真正配过的那几条淹掉。新增走「添加」按钮的组合选择器。
 *
 * 与本 Tab 其他区块不同，这里的改动**立即生效**，不走统一保存——
 * 故表头要明确说出来，否则管理员会以为拨了开关还没提交。
 */
export default function ManualTestSection() {
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const [rows, setRows] = useState<ManualTestRow[]>([]);
  const [tiers, setTiers] = useState<TierView[]>([]);
  const [loading, setLoading] = useState(true);
  const [togglingKey, setTogglingKey] = useState<string | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [picking, setPicking] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const { items } = await fetchManualTests();
      setRows(items);
    } catch (e) {
      message.error(e instanceof Error ? e.message : '加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // 组合选择器的数据源。只在点开「添加」时才拉——这份骨架有几百个组合，
  // 不该在进入 Tab 时就拿。
  useEffect(() => {
    if (!picking || tiers.length > 0) return;
    void (async () => {
      try {
        const cfg = await fetchConfig();
        setTiers(cfg.tiers);
      } catch (e) {
        message.error(e instanceof Error ? e.message : '加载档位失败');
      }
    })();
  }, [picking, tiers.length]);

  /**
   * 拨对外开关。复用保存端点（不带 image 字段即只改元数据），
   * 故不需要新增 PATCH 路由。
   */
  const toggleVisible = useCallback(async (row: ManualTestRow, next: boolean) => {
    const key = `${row.tier_id}|${row.model}`;
    setTogglingKey(key);
    try {
      const form = new FormData();
      form.set('tier', row.tier_id);
      form.set('model', row.model);
      form.set('conclusion', row.conclusion);
      form.set('tested_on', row.tested_on);
      form.set('public_visible', String(next));
      await saveManualTest(form);
      await load();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '保存失败');
    } finally {
      setTogglingKey(null);
    }
  }, [load]);

  const handleDelete = useCallback(
    async (row: ManualTestRow) => {
      try {
        await deleteManualTest(row.tier_id, row.model);
        message.success('已删除');
        await load();
      } catch (e) {
        message.error(e instanceof Error ? e.message : '删除失败');
      }
    },
    [load],
  );

  const columns = useMemo<ColumnsType<ManualTestRow>>(
    () => [
      {
        title: '档位',
        key: 'tier',
        render: (_, row) => (
          <span>
            {row.parent_tier_name ? `${row.parent_tier_name} / ` : ''}
            {row.tier_name}
            {row.orphan && (
              <Tag color="warning" style={{ marginLeft: 6 }}>
                {t('Manual test orphan')}
              </Tag>
            )}
          </span>
        ),
      },
      {
        title: '模型',
        dataIndex: 'model',
        key: 'model',
        render: (v: string) => <span style={{ fontFamily: 'var(--mono)' }}>{v}</span>,
      },
      {
        title: '截图',
        key: 'image',
        // 这里是唯一出现缩略图的地方：仅管理员可见、条目数个位数到几十，
        // 故直接用原图 + CSS 限高，不需要服务端派生缩略图。
        render: (_, row) =>
          row.image_missing ? (
            <Tag color="error">{t('Manual test image missing')}</Tag>
          ) : (
            <img className="manual-row-thumb" src={row.image_url} alt={`${row.model} 实测截图`} />
          ),
      },
      {
        title: '结论',
        dataIndex: 'conclusion',
        key: 'conclusion',
        ellipsis: true,
        // 结论与日期即便图没了也照常显示：它们是人写的，有价值，
        // 管理员要据此判断是重传还是删掉。
        render: (v: string) => v || <span className="muted">{t('Manual test no conclusion')}</span>,
      },
      {
        title: '分数',
        dataIndex: 'score',
        key: 'score',
        width: 72,
        // 后端对这张表原样下发 -1 哨兵值（表格只给管理员，不脱敏）。
        // 判 < 0 而非真值：0 分是合法取值，要显示成 0 而不是「未填」。
        render: (v: number) =>
          v < 0 ? <span className="muted">未填</span> : <span>{v}</span>,
      },
      { title: '实测日期', dataIndex: 'tested_on', key: 'tested_on' },
      {
        title: '对外展示',
        key: 'public',
        render: (_, row) => (
          <Switch
            size="small"
            checked={row.public_visible}
            loading={togglingKey === `${row.tier_id}|${row.model}`}
            // 图没了就不该还能对外打开——那样访客侧会出现一个空位。
            disabled={row.image_missing || row.orphan}
            onChange={(next) => void toggleVisible(row, next)}
          />
        ),
      },
      {
        title: '最后更新',
        dataIndex: 'updated_at',
        key: 'updated_at',
        render: (v: number) => <span className="muted">{formatFullTime(v)}</span>,
      },
      {
        title: '操作',
        key: 'actions',
        render: (_, row) => (
          <Space size={4}>
            {/* 孤儿与缺图的行只给删除：编辑要先能取到图，而孤儿组合
                连 isConfigured 都不过，保存会被服务端拒掉。 */}
            {!row.orphan && !row.image_missing && (
              <Button
                type="link"
                size="small"
                onClick={() =>
                  setEditing({
                    tier: row.tier_id,
                    model: row.model,
                    current: {
                      image_url: row.image_url,
                      conclusion: row.conclusion,
                      tested_on: row.tested_on,
                      public_visible: row.public_visible,
                    },
                  })
                }
              >
                编辑
              </Button>
            )}
            <Popconfirm
              title="删除这条人工实测结果"
              description="截图与结论会一起删掉，不可恢复。"
              okText="删除"
              cancelText="取消"
              okButtonProps={{ danger: true }}
              onConfirm={() => void handleDelete(row)}
            >
              <Button type="link" size="small" danger>
                删除
              </Button>
            </Popconfirm>
          </Space>
        ),
      },
    ],
    [t, togglingKey, toggleVisible, handleDelete],
  );

  if (loading && rows.length === 0) {
    return (
      <div style={{ display: 'grid', placeItems: 'center', padding: 40 }}>
        <Spin />
      </div>
    );
  }

  return (
    <>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 12 }}
        message={t('Manual test applies immediately')}
      />

      <div style={{ marginBottom: 12 }}>
        <Button icon={<PlusOutlined />} onClick={() => setPicking(true)}>
          添加
        </Button>
      </div>

      <Table
        rowKey={(row) => `${row.tier_id}|${row.model}`}
        columns={columns}
        dataSource={rows}
        size="small"
        pagination={false}
        // 缺图与孤儿整行标出来，让管理员一眼看到哪些需要处理。
        rowClassName={(row) => (row.image_missing || row.orphan ? 'manual-row-warn' : '')}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={t('No manual test results configured yet')}
            />
          ),
        }}
      />

      <ComboPicker
        open={picking}
        tiers={tiers}
        configured={rows}
        onCancel={() => setPicking(false)}
        onPick={(tier, model) => {
          setPicking(false);
          // 选到已配置的组合要按"编辑"开，不能按"新建"开——后者会让表单
          // 空着打开，保存即覆盖掉已有的结论与截图，且不给任何提示。
          const existing = rows.find((r) => r.tier_id === tier && r.model === model);
          setEditing({
            tier,
            model,
            current: existing
              ? {
                  image_url: existing.image_url,
                  conclusion: existing.conclusion,
                  tested_on: existing.tested_on,
                  public_visible: existing.public_visible,
                }
              : undefined,
          });
        }}
      />

      {editing && (
        <ManualTestForm
          tierID={editing.tier}
          model={editing.model}
          current={editing.current}
          open
          onClose={() => setEditing(null)}
          onSaved={() => void load()}
        />
      )}
    </>
  );
}

/** 新增时选组合。档位与模型都带搜索——组合数是几百个。 */
function ComboPicker({
  open,
  tiers,
  configured,
  onCancel,
  onPick,
}: {
  open: boolean;
  tiers: TierView[];
  /** 已配置的条目。用于在选项上标注，避免误选后覆盖。 */
  configured: ManualTestRow[];
  onCancel: () => void;
  onPick: (tier: string, model: string) => void;
}) {
  const [tier, setTier] = useState<string | undefined>();
  const [model, setModel] = useState<string | undefined>();

  // 每次打开都清空：上次选过的组合留在这里会让人以为已经选好了。
  useEffect(() => {
    if (open) {
      setTier(undefined);
      setModel(undefined);
    }
  }, [open]);

  const models = tiers.find((t) => t.id === tier)?.models ?? [];
  const alreadyConfigured =
    !!tier && !!model && configured.some((r) => r.tier_id === tier && r.model === model);

  return (
    <Modal
      open={open}
      title="选择要配置的组合"
      onCancel={onCancel}
      okText="下一步"
      okButtonProps={{ disabled: !tier || !model }}
      onOk={() => tier && model && onPick(tier, model)}
      destroyOnClose
    >
      <div className="manual-form-field">
        <label>档位</label>
        <Select
          style={{ width: '100%' }}
          showSearch
          optionFilterProp="label"
          placeholder="选择档位或分组"
          value={tier}
          onChange={(v) => {
            setTier(v);
            setModel(undefined);
          }}
          options={tiers.map((item) => ({
            value: item.id,
            label: item.parent_tier_name
              ? `${item.parent_tier_name} / ${item.name}`
              : item.name,
          }))}
        />
      </div>
      <div className="manual-form-field">
        <label>模型</label>
        <Select
          style={{ width: '100%' }}
          showSearch
          optionFilterProp="label"
          placeholder={tier ? '选择模型' : '请先选择档位'}
          disabled={!tier}
          value={model}
          onChange={setModel}
          // 已配置的标出来：几百个组合里选中一个已有条目很容易，
          // 而选完直接进表单的话，"这是新建还是编辑"看不出来。
          options={models.map((m) => {
            const taken = configured.some((r) => r.tier_id === tier && r.model === m.model);
            return {
              value: m.model,
              label: taken ? `${m.model}（已配置，将打开编辑）` : m.model,
            };
          })}
        />
      </div>
      {alreadyConfigured && (
        <Alert
          type="info"
          showIcon
          message="该组合已有人工实测结果，下一步将打开它的编辑表单，不会新建。"
        />
      )}
    </Modal>
  );
}
