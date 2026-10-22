/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import React, { useState, useEffect, useCallback } from 'react';
import {
  Modal,
  Button,
  Spin,
  Typography,
  Banner,
  Collapsible,
  Table,
  Tag,
} from '@douyinfe/semi-ui';
import { IconChevronDown, IconChevronUp } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const { Text } = Typography;

// 两种失效方式的后果与可逆性不同，弹窗文案与行为也不同。
// delete  —— 不可逆，执行级联（摘掉令牌引用、用户分组回落 default、清理 option）
// unselect —— 可逆（勾回来即恢复），只预警不级联；级联会把可逆操作变成不可逆
export const IMPACT_KIND_DELETE = 'delete';
export const IMPACT_KIND_UNSELECT = 'unselect';

const BUCKET_BECOME_EMPTY = 'become_empty';
const BUCKET_HEAD_BROKEN = 'head_broken';

export default function GroupImpactModal({
  visible,
  groupName,
  kind,
  onClose,
  onConfirmed,
}) {
  const { t } = useTranslation();
  const [impact, setImpact] = useState(null);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [expanded, setExpanded] = useState(false);

  const isDelete = kind === IMPACT_KIND_DELETE;

  const loadImpact = useCallback(async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/group/impact', {
        params: { group_name: groupName, kind },
      });
      if (!res?.data?.success) {
        showError(res?.data?.message || t('Failed to analyze group impact'));
        return;
      }
      setImpact(res.data.data);
    } catch (e) {
      showError(e?.message || t('Failed to analyze group impact'));
    } finally {
      setLoading(false);
    }
  }, [groupName, kind, t]);

  useEffect(() => {
    if (!visible || !groupName) {
      setImpact(null);
      setExpanded(false);
      setSubmitting(false);
      return;
    }
    loadImpact();
  }, [visible, groupName, kind, loadImpact]);

  const handleConfirm = async () => {
    // 取消勾选不调后端：仅改本地表格状态，随页面「保存」按钮统一提交，
    // 保持该操作可逆
    if (!isDelete) {
      onConfirmed && onConfirmed();
      onClose && onClose();
      return;
    }
    setSubmitting(true);
    try {
      const res = await API.post('/api/group/delete', {
        group_name: groupName,
        dry_run: false,
      });
      if (!res?.data?.success) {
        showError(res?.data?.message || t('Failed to delete group'));
        return;
      }
      const d = res.data.data || {};
      showSuccess(
        t('Group deleted. Affected tokens: {{tokens}}, users: {{users}}', {
          tokens: d.tokens ?? 0,
          users: d.users ?? 0,
        }),
      );
      onConfirmed && onConfirmed(d);
      onClose && onClose();
    } catch (e) {
      showError(e?.message || t('Failed to delete group'));
    } finally {
      setSubmitting(false);
    }
  };

  const criticalCount = isDelete
    ? (impact?.tokens_become_empty ?? 0)
    : (impact?.tokens_head_broken ?? 0);

  const renderSummary = () => {
    if (!impact) return null;
    const total = impact.tokens ?? 0;

    if (total === 0 && (impact.users ?? 0) === 0) {
      return (
        <Banner
          type='info'
          description={t('No tokens or users currently reference this group.')}
          closeIcon={null}
          fullMode={false}
        />
      );
    }

    return (
      <div
        style={{
          border: '1px solid var(--semi-color-border)',
          borderRadius: 4,
          padding: 12,
          display: 'flex',
          flexDirection: 'column',
          gap: 6,
        }}
      >
        <div style={{ fontWeight: 500 }}>{t('Impact preview')}</div>
        <div>{t('Affected tokens: {{count}}', { count: total })}</div>
        <div style={{ paddingLeft: 16, color: 'var(--semi-color-text-1)' }}>
          {t('Still have other groups: {{count}}', {
            count: impact.tokens_remain_others ?? 0,
          })}
        </div>
        <div style={{ paddingLeft: 16, color: 'var(--semi-color-text-1)' }}>
          {isDelete
            ? t('Will have no group left: {{count}}', { count: criticalCount })
            : t('Primary group becomes unusable: {{count}}', {
                count: criticalCount,
              })}
        </div>
        {isDelete && (
          <div>
            {t('Affected users: {{count}}', { count: impact.users ?? 0 })}
          </div>
        )}
        <div>
          {t('Affected settings: {{names}}', {
            names: (impact.options || []).join(', ') || '—',
          })}
        </div>
      </div>
    );
  };

  // 后果说明必须给出，否则管理员无从判断。置空令牌的计费倍率会变化，
  // 首位失效的令牌则直接不可用。
  const renderConsequence = () => {
    if (!impact || criticalCount === 0) return null;
    return (
      <Banner
        type='warning'
        description={
          isDelete
            ? t(
                "Tokens left without any group will fall back to their owner's default group for billing, which may change the applied ratio.",
              )
            : t(
                'For these tokens the group being unselected is their primary group, so requests will be rejected before multi-group fallback can apply. Re-checking "User selectable" restores them.',
              )
        }
        closeIcon={null}
        fullMode={false}
      />
    );
  };

  const renderCritical = () => {
    const rows = impact?.critical || [];
    if (rows.length === 0) return null;
    const remainOthers = impact?.tokens_remain_others ?? 0;

    const columns = [
      {
        title: t('需关注的令牌'),
        dataIndex: 'name',
        render: (text) => text || <Text type='tertiary'>-</Text>,
      },
      { title: t('所属用户'), dataIndex: 'username' },
      {
        title: t('后果'),
        dataIndex: 'bucket',
        render: (bucket) =>
          bucket === BUCKET_BECOME_EMPTY ? (
            <Tag color='orange'>{t('将无分组')}</Tag>
          ) : bucket === BUCKET_HEAD_BROKEN ? (
            <Tag color='red'>{t('将不可用')}</Tag>
          ) : (
            <Tag>{bucket}</Tag>
          ),
      },
    ];

    return (
      <div>
        <Button
          theme='borderless'
          size='small'
          icon={expanded ? <IconChevronUp /> : <IconChevronDown />}
          onClick={() => setExpanded((v) => !v)}
        >
          {expanded
            ? t('收起受影响令牌')
            : t('展开需关注的令牌（{{count}}）', { count: rows.length })}
        </Button>
        <Collapsible isOpen={expanded} keepDOM>
          <div style={{ marginTop: 8 }}>
            <Table
              columns={columns}
              dataSource={rows}
              rowKey='id'
              size='small'
              pagination={false}
              scroll={{ y: 240 }}
            />
            {/* 明确交代未列出的那部分去哪了：列表只含后果重的两类，
                仅失去一个降级目标的令牌不逐条列出，否则数字对不上会让人以为漏了 */}
            {remainOthers > 0 && (
              <Text
                type='tertiary'
                size='small'
                style={{ marginTop: 6, display: 'block' }}
              >
                {t('其余 {{count}} 个令牌仍有其他可用分组，不受影响', {
                  count: remainOthers,
                })}
              </Text>
            )}
            {impact?.critical_truncated && (
              <Text
                type='tertiary'
                size='small'
                style={{ marginTop: 6, display: 'block' }}
              >
                {t('Only the first {{count}} are listed.', {
                  count: rows.length,
                })}
              </Text>
            )}
          </div>
        </Collapsible>
      </div>
    );
  };

  return (
    <Modal
      title={
        isDelete
          ? t('Delete group "{{name}}"', { name: groupName })
          : t('Unselect "User selectable" for "{{name}}"', { name: groupName })
      }
      visible={visible}
      onCancel={submitting ? undefined : onClose}
      maskClosable={false}
      width={640}
      footer={
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <Button onClick={onClose} disabled={submitting}>
            {t('Cancel')}
          </Button>
          <Button
            theme='solid'
            type={isDelete ? 'danger' : 'warning'}
            onClick={handleConfirm}
            loading={submitting}
            disabled={loading}
          >
            {isDelete ? t('确认删除') : t('确认取消勾选')}
          </Button>
        </div>
      }
    >
      <Spin spinning={loading || submitting}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          {renderSummary()}
          {renderConsequence()}
          {renderCritical()}
          <Banner
            type={isDelete ? 'danger' : 'info'}
            description={
              isDelete
                ? t('This operation cannot be undone.')
                : t(
                    'The group itself is kept. This only hides it from user selection, and can be reverted by re-checking the box.',
                  )
            }
            closeIcon={null}
            fullMode={false}
          />
        </div>
      </Spin>
    </Modal>
  );
}
