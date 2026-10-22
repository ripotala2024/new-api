import React, { useState, useCallback, useMemo, useRef } from 'react';
import {
  Button,
  Input,
  InputNumber,
  Checkbox,
  Typography,
  Tooltip,
} from '@douyinfe/semi-ui';
import { IconPlus, IconDelete, IconEdit } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import CardTable from '../../../../components/common/ui/CardTable';
import RenameGroupModal from './RenameGroupModal';
import GroupImpactModal, {
  IMPACT_KIND_DELETE,
  IMPACT_KIND_UNSELECT,
} from './GroupImpactModal';

const { Text } = Typography;

let _idCounter = 0;
const uid = () => `gr_${++_idCounter}`;

function parseJSON(str, fallback) {
  if (!str || !str.trim()) return fallback;
  try {
    return JSON.parse(str);
  } catch {
    return fallback;
  }
}

function buildRows(groupRatioStr, userUsableGroupsStr) {
  const ratioMap = parseJSON(groupRatioStr, {});
  const usableMap = parseJSON(userUsableGroupsStr, {});

  const allNames = new Set([
    ...Object.keys(ratioMap),
    ...Object.keys(usableMap),
  ]);

  return Array.from(allNames).map((name) => ({
    _id: uid(),
    name,
    ratio: ratioMap[name] ?? 1,
    selectable: name in usableMap,
    description: usableMap[name] ?? '',
  }));
}

export function serializeGroupTable(rows) {
  const groupRatio = {};
  const userUsableGroups = {};

  rows.forEach((row) => {
    if (!row.name) return;
    groupRatio[row.name] = row.ratio;
    if (row.selectable) {
      userUsableGroups[row.name] = row.description;
    }
  });

  return {
    GroupRatio: JSON.stringify(groupRatio, null, 2),
    UserUsableGroups: JSON.stringify(userUsableGroups, null, 2),
  };
}

const RESERVED_GROUPS = ['default', 'auto'];

export default function GroupTable({
  groupRatio,
  userUsableGroups,
  onChange,
  onRenamed,
  onDeleted,
}) {
  const { t } = useTranslation();

  const [rows, setRows] = useState(() =>
    buildRows(groupRatio, userUsableGroups),
  );

  const [renameOpen, setRenameOpen] = useState(false);
  const [renameOriginal, setRenameOriginal] = useState('');
  // 影响确认弹窗：删除与取消勾选共用，kind 决定文案与是否调后端
  const [impactState, setImpactState] = useState({
    open: false,
    groupName: '',
    kind: IMPACT_KIND_DELETE,
    rowId: null,
  });

  // Use functional setRows to keep updateRow/addRow/removeRow referentially
  // stable, preventing columns useMemo from rebuilding on every keystroke
  // which causes the Input cursor to jump to end (cursor reset bug).
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;

  const emitAndSet = useCallback((updater) => {
    setRows((prev) => {
      const next = typeof updater === 'function' ? updater(prev) : updater;
      onChangeRef.current?.(serializeGroupTable(next));
      return next;
    });
  }, []);

  const updateRow = useCallback(
    (id, field, value) => {
      emitAndSet((prev) =>
        prev.map((r) => (r._id === id ? { ...r, [field]: value } : r)),
      );
    },
    [emitAndSet],
  );

  const addRow = useCallback(() => {
    emitAndSet((prev) => {
      const existingNames = new Set(prev.map((r) => r.name));
      let counter = 1;
      let newName = `group_${counter}`;
      while (existingNames.has(newName)) {
        counter++;
        newName = `group_${counter}`;
      }
      return [
        ...prev,
        {
          _id: uid(),
          name: newName,
          ratio: 1,
          selectable: true,
          description: '',
          // 标记本会话内新增、尚未保存到服务端的行。不能靠「名字是否在
          // groupRatio prop 中」判断：父组件会把本组件 onChange 的结果回传为
          // prop，新增行同样会出现在其中。
          _isNew: true,
        },
      ];
    });
  }, [emitAndSet]);

  const removeRow = useCallback(
    (id) => {
      emitAndSet((prev) => prev.filter((r) => r._id !== id));
    },
    [emitAndSet],
  );

  // 新增但尚未保存的分组不存在于服务端，无令牌可引用，直接本地删行即可。
  // 已存在的分组必须走影响确认 + 后端级联，否则令牌侧会残留失效分组名，
  // 导致编辑令牌报「无权将令牌分配到分组 X」。
  const handleDeleteClick = useCallback(
    (record) => {
      if (record._isNew) {
        removeRow(record._id);
        return;
      }
      setImpactState({
        open: true,
        groupName: record.name,
        kind: IMPACT_KIND_DELETE,
        rowId: record._id,
      });
    },
    [removeRow],
  );

  // 勾选「用户可选」是放开权限，无需预警；取消勾选会让令牌失去该分组，
  // 需先告知影响。分组本身保留，故只预警不级联。
  const handleSelectableChange = useCallback(
    (record, checked) => {
      // 勾选是放开权限；新增行还不存在于服务端，无令牌可引用
      if (checked || record._isNew) {
        updateRow(record._id, 'selectable', checked);
        return;
      }
      setImpactState({
        open: true,
        groupName: record.name,
        kind: IMPACT_KIND_UNSELECT,
        rowId: record._id,
      });
    },
    [updateRow],
  );

  const closeImpact = useCallback(
    () => setImpactState((prev) => ({ ...prev, open: false })),
    [],
  );

  const handleImpactConfirmed = useCallback(() => {
    const { kind, rowId } = impactState;
    if (kind === IMPACT_KIND_DELETE) {
      // 后端已级联并回写内存配置，重载 options 让表格与服务端一致
      onDeleted && onDeleted();
      return;
    }
    updateRow(rowId, 'selectable', false);
  }, [impactState, onDeleted, updateRow]);

  const groupNames = useMemo(() => rows.map((r) => r.name), [rows]);

  const duplicateNames = useMemo(() => {
    const counts = {};
    groupNames.forEach((n) => {
      counts[n] = (counts[n] || 0) + 1;
    });
    return new Set(Object.keys(counts).filter((k) => counts[k] > 1));
  }, [groupNames]);

  // Use ref so column render functions always read the latest duplicate set
  // without adding duplicateNames to columns deps (which would break cursor).
  const duplicateNamesRef = useRef(duplicateNames);
  duplicateNamesRef.current = duplicateNames;

  const columns = useMemo(
    () => [
      {
        title: t('分组名称'),
        dataIndex: 'name',
        key: 'name',
        width: 180,
        render: (_, record) => (
          <Tooltip
            content={t(
              'Use rename button for cascading group rename',
            )}
            position='top'
          >
            <Input
              size='small'
              value={record.name}
              disabled
              status={
                duplicateNamesRef.current.has(record.name) ? 'warning' : undefined
              }
            />
          </Tooltip>
        ),
      },
      {
        title: t('倍率'),
        dataIndex: 'ratio',
        key: 'ratio',
        width: 120,
        render: (_, record) => (
          <InputNumber
            size='small'
            min={0}
            step={0.1}
            value={record.ratio}
            style={{ width: '100%' }}
            onChange={(v) => updateRow(record._id, 'ratio', v ?? 0)}
          />
        ),
      },
      {
        title: t('用户可选'),
        dataIndex: 'selectable',
        key: 'selectable',
        width: 90,
        align: 'center',
        render: (_, record) => (
          <Checkbox
            checked={record.selectable}
            onChange={(e) => handleSelectableChange(record, e.target.checked)}
          />
        ),
      },
      {
        title: t('描述'),
        dataIndex: 'description',
        key: 'description',
        render: (_, record) =>
          record.selectable ? (
            <Input
              size='small'
              value={record.description}
              placeholder={t('分组描述')}
              onChange={(v) => updateRow(record._id, 'description', v)}
            />
          ) : (
            <Text type='tertiary' size='small'>
              -
            </Text>
          ),
      },
      {
        title: '',
        key: 'actions',
        width: 90,
        render: (_, record) => {
          const reserved = RESERVED_GROUPS.includes(record.name);
          return (
            <div style={{ display: 'flex', gap: 4, justifyContent: 'flex-end' }}>
              <Tooltip
                content={
                  reserved
                    ? t('Cannot rename reserved group')
                    : t('Rename group with cascade')
                }
                position='top'
              >
                <Button
                  icon={<IconEdit />}
                  type='primary'
                  theme='borderless'
                  size='small'
                  disabled={reserved || !record.name}
                  onClick={() => {
                    setRenameOriginal(record.name);
                    setRenameOpen(true);
                  }}
                />
              </Tooltip>
              {/* 保留分组不可删除：default 是 users.group 的回落目标与系统默认分组，
                  auto 是多分组路由的特殊标记，删除任一都会让大量令牌与用户失去兜底。
                  后端 validateDelete 同样守卫，此处仅为提前阻断。 */}
              <Tooltip
                content={
                  reserved
                    ? t('Cannot delete reserved group')
                    : t('Delete group with impact preview')
                }
                position='top'
              >
                <Button
                  icon={<IconDelete />}
                  type='danger'
                  theme='borderless'
                  size='small'
                  disabled={reserved || !record.name}
                  onClick={() => handleDeleteClick(record)}
                />
              </Tooltip>
            </div>
          );
        },
      },
    ],
    [t, updateRow, handleDeleteClick, handleSelectableChange],
  );

  return (
    <div>
      <CardTable
        columns={columns}
        dataSource={rows}
        rowKey='_id'
        hidePagination
        size='small'
        empty={<Text type='tertiary'>{t('暂无分组，点击下方按钮添加')}</Text>}
      />
      <div className='mt-3 flex justify-center'>
        <Button icon={<IconPlus />} theme='outline' onClick={addRow}>
          {t('添加分组')}
        </Button>
      </div>
      {duplicateNames.size > 0 && (
        <Text type='warning' size='small' className='mt-2 block'>
          {t('存在重复的分组名称：')}
          {Array.from(duplicateNames).join(', ')}
        </Text>
      )}
      <RenameGroupModal
        visible={renameOpen}
        originalName={renameOriginal}
        onClose={() => setRenameOpen(false)}
        onSuccess={() => {
          if (typeof onRenamed === 'function') {
            onRenamed();
          }
        }}
      />
      <GroupImpactModal
        visible={impactState.open}
        groupName={impactState.groupName}
        kind={impactState.kind}
        onClose={closeImpact}
        onConfirmed={handleImpactConfirmed}
      />
    </div>
  );
}
