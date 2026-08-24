/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

For commercial licensing, please contact support@quantumnous.com
*/

import React, { useEffect, useState } from 'react';
import {
  Modal,
  Switch,
  Select,
  Tag,
  Space,
  Typography,
  Banner,
  Toast,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, renderGroupOption, isAdmin } from '../../../../helpers';

const { Text } = Typography;

const parseGroups = (raw) => {
  if (!raw) return [];
  try {
    const v = typeof raw === 'string' ? JSON.parse(raw) : raw;
    return Array.isArray(v) ? v.filter((g) => typeof g === 'string' && g) : [];
  } catch (_) {
    return [];
  }
};

const AvailableGroupsModal = ({
  visible,
  token,
  onClose,
  onSaved,
  adminView = false,
}) => {
  const { t } = useTranslation();
  const isAdminUser = isAdmin();
  // 管理员视图仅在确实具备管理员身份时生效，避免普通用户误打 admin 接口
  const useAdminApi = !!adminView && isAdminUser;
  const [groupOptions, setGroupOptions] = useState([]);
  const [smartRoute, setSmartRoute] = useState(false);
  const [ordered, setOrdered] = useState([]);
  const [dragIndex, setDragIndex] = useState(null);
  const [saving, setSaving] = useState(false);

  const ratioOf = (g) => {
    const found = groupOptions.find((o) => o.value === g);
    return found ? found.ratio : undefined;
  };
  // 名称口径与下拉选项 renderGroupOption 第一行一致，避免选择态与优先级列表两套称呼
  const nameOf = (g) => {
    const found = groupOptions.find((o) => o.value === g);
    return found ? found.displayName || found.value : g;
  };
  // 非 tag 模式下后端把 display_name 塞进 desc，此时描述与名称同值，不重复渲染
  const descOf = (g) => {
    const found = groupOptions.find((o) => o.value === g);
    if (!found || !found.desc) return '';
    return found.desc === nameOf(g) ? '' : found.desc;
  };

  const loadGroups = async () => {
    // 可用分组必须按令牌所有者取，口径与后端 UpdateTokenAdmin 的
    // validateTokenGroups(令牌所有者 group/tag) 一致。若用管理员自己的
    // /self/groups，会出现「下拉里选得到但保存被判无权」或「所有者独有分组看不见」。
    const ownerId = token?.user_id;
    const url =
      useAdminApi && ownerId
        ? `/api/user/${ownerId}/groups`
        : '/api/user/self/groups';
    const res = await API.get(url);
    const { success, message, data } = res.data;
    if (!success) {
      showError(t(message));
      return;
    }
    // label 必须唯一：Semi 多选内部用 label 作 selection map 的 key，
    // 若多个分组描述(desc)相同会导致选中态串台。故 label 用唯一的 group key，
    // 描述另存 desc 字段供 renderGroupOption 副标题显示。
    const opts = Object.entries(data).map(([group, info]) => ({
      label: group,
      desc: info.desc,
      value: group,
      ratio: info.ratio,
      displayName: info.display_name || '',
    }));
    setGroupOptions(opts);
  };

  useEffect(() => {
    if (!visible || !token) return;
    loadGroups();
    // 开关状态读令牌自身的 smart_route_enabled，不再锚定 group==='auto'
    setSmartRoute(token.smart_route_enabled || false);
    const parsed = parseGroups(token.groups);
    // group 未被 groups 吸纳时补进首位，与后端 NormalizeGroups 规则 1 一致
    const merged =
      token.group && !parsed.includes(token.group)
        ? [token.group, ...parsed]
        : parsed.length > 0
        ? parsed
        : token.group
        ? [token.group]
        : [];
    setOrdered(merged);
    // owner 变化必须重取选项：不同用户的可用分组集合不同
  }, [visible, token?.id, token?.user_id, useAdminApi]);

  const addGroup = (vals) => {
    // vals 来自多选；保持已有顺序，追加新选，去重
    const next = [];
    const seen = new Set();
    [...ordered, ...vals].forEach((g) => {
      if (g && !seen.has(g)) {
        seen.add(g);
        if (vals.includes(g)) next.push(g);
      }
    });
    setOrdered(next);
  };

  // 保底一个分组，不允许移除最后一项
  const removeGroup = (g) =>
    setOrdered((prev) => (prev.length <= 1 ? prev : prev.filter((x) => x !== g)));

  const onDrop = (targetIdx) => {
    if (dragIndex === null || dragIndex === targetIdx) return;
    setOrdered((prev) => {
      const arr = [...prev];
      const [moved] = arr.splice(dragIndex, 1);
      arr.splice(targetIdx, 0, moved);
      return arr;
    });
    setDragIndex(null);
  };

  const handleSave = async () => {
    // 分组必填：空列表会让令牌降级为跟随用户默认分组，等同于丢失多分组配置
    if (ordered.length === 0) {
      showError(t('Select at least one group'));
      return;
    }
    setSaving(true);
    try {
      const payload = {
        ...token,
        // 不变式：group 恒等于首位
        group: ordered[0],
        smart_route_enabled: smartRoute,
        groups: JSON.stringify(ordered),
      };
      // /api/token/ 走 GetTokenByIds(id, 当前登录用户)，改他人令牌必然 record not found；
      // 管理员视图须走 /api/token/all（GetTokenById，不带 user_id 约束）
      const res = await API.put(
        useAdminApi ? '/api/token/all' : '/api/token/',
        payload,
      );
      if (res.data.success) {
        Toast.success(t('Saved available groups'));
        onSaved && onSaved();
        onClose && onClose();
      } else {
        showError(t(res.data.message));
      }
    } catch (e) {
      showError(e.message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      title={t('Available Groups')}
      visible={visible}
      onCancel={onClose}
      onOk={handleSave}
      confirmLoading={saving}
      okButtonProps={{ disabled: ordered.length === 0 }}
      width={560}
    >
      <Space vertical align='start' style={{ width: '100%' }} spacing='medium'>
        <Space>
          <Switch checked={smartRoute} onChange={setSmartRoute} />
          <Text strong>{t('Smart Routing')}</Text>
        </Space>
        <Banner
          type={smartRoute ? 'info' : 'warning'}
          description={
            smartRoute
              ? t('Smart routing on — when a group\'s channels all fail, retry continues across the next matching groups in priority order.')
              : t('Smart routing off — routes only within the highest-priority group that serves the model; returns error when that group is exhausted.')
          }
          closeIcon={null}
        />

        {(
          <>
            <div style={{ width: '100%' }}>
              <Text strong>{t('Group priority selection')}</Text>
              <Text type='tertiary' style={{ marginLeft: 8 }}>
                {t('Selected {{count}} groups', { count: ordered.length })}
              </Text>
              <Select
                multiple
                value={ordered}
                optionList={groupOptions}
                renderOptionItem={renderGroupOption}
                // 已选 chips 默认渲染 option.label，而 label 恒为 group key（见上方
                // groupOptions 构造注释），会与下拉候选项、下方优先级列表的 tag 显示名
                // 不一致。这里显式改为与 nameOf / renderGroupOption 同一口径。
                // 不改 label：Semi 用 label 作 selection map 的 key，且移除 tag 也按
                // label 定位（getTagItem 取 item[0]），显示名可能重名，改 label 会串台。
                renderSelectedItem={(optionNode) => ({
                  isRenderInTag: true,
                  content: optionNode.displayName || optionNode.value,
                })}
                onChange={addGroup}
                style={{ width: '100%', marginTop: 8 }}
              />
            </div>

            <Text type='tertiary' size='small'>
              {t('Order = group priority; smart routing decides channel ordering; at least one group is required.')}
            </Text>
            <Text type='warning' size='small'>
              {t('Binding too many groups amplifies retry latency')}
            </Text>

            <div style={{ width: '100%' }}>
              <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                <Text strong>{t('Current priority order')}</Text>
                <Text type='tertiary' size='small'>{t('Drag to reorder')}</Text>
              </Space>
              {ordered.length === 0 && (
                <Banner
                  type='danger'
                  description={t('Select at least one group')}
                  closeIcon={null}
                />
              )}
              {ordered.map((g, idx) => (
                <div
                  key={g}
                  draggable
                  onDragStart={() => setDragIndex(idx)}
                  onDragOver={(e) => e.preventDefault()}
                  onDrop={() => onDrop(idx)}
                  style={{
                    display: 'flex',
                    // 描述换行后行高不定，两端元素贴顶比居中更整齐
                    alignItems: 'flex-start',
                    gap: 12,
                    padding: '8px 12px',
                    marginTop: 8,
                    border: '1px solid var(--semi-color-border)',
                    borderRadius: 8,
                    cursor: 'grab',
                  }}
                >
                  {/* 长描述会挤压兄弟节点，导致 Tag 内文字被 Semi 的 ellipsis 截断，
                      故固定两端不收缩，仅让文本列伸缩并整行换行 */}
                  <Tag
                    color='blue'
                    style={{ flexShrink: 0, whiteSpace: 'nowrap' }}
                  >
                    {t('Priority {{n}}', { n: idx + 1 })}
                  </Tag>
                  <div
                    style={{
                      flex: 1,
                      minWidth: 0,
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 2,
                    }}
                  >
                    <Text
                      strong
                      style={{
                        whiteSpace: 'normal',
                        wordBreak: 'break-word',
                      }}
                    >
                      {nameOf(g)}
                    </Text>
                    {descOf(g) && (
                      <Text
                        type='secondary'
                        size='small'
                        style={{
                          whiteSpace: 'normal',
                          wordBreak: 'break-word',
                        }}
                      >
                        {descOf(g)}
                      </Text>
                    )}
                  </div>
                  <span style={{ flexShrink: 0 }}>
                    {ratioOf(g) != null && <Tag>{ratioOf(g)}x</Tag>}
                  </span>
                  <Text
                    link={ordered.length > 1}
                    type={ordered.length > 1 ? undefined : 'tertiary'}
                    onClick={() => removeGroup(g)}
                    style={{
                      cursor: ordered.length > 1 ? 'pointer' : 'not-allowed',
                      flexShrink: 0,
                    }}
                  >
                    ✕
                  </Text>
                </div>
              ))}
            </div>
          </>
        )}
      </Space>
    </Modal>
  );
};

export default AvailableGroupsModal;
