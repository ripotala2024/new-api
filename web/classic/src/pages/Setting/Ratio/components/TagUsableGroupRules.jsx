import React, { useState, useCallback, useMemo } from 'react';
import {
  Button,
  Collapsible,
  Input,
  Select,
  Tag,
  Typography,
  Popconfirm,
} from '@douyinfe/semi-ui';
import {
  IconPlus,
  IconDelete,
  IconChevronDown,
  IconChevronUp,
  IconEdit,
} from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import TagRenameModal from './TagRenameModal';

const { Text } = Typography;

let _idCounter = 0;
const uid = () => `tug_${++_idCounter}`;

function parseJSON(str) {
  if (!str || !str.trim()) return {};
  try { return JSON.parse(str); } catch { return {}; }
}

function flattenRules(nested) {
  const rules = [];
  for (const [tag, inner] of Object.entries(nested)) {
    if (typeof inner !== 'object' || inner === null) continue;
    for (const [groupName, desc] of Object.entries(inner)) {
      rules.push({
        _id: uid(),
        tag,
        groupName,
        description: typeof desc === 'string' ? desc : '',
      });
    }
  }
  return rules;
}

function nestRules(rules) {
  const result = {};
  rules.forEach(({ tag, groupName, description }) => {
    if (!tag || !groupName) return;
    if (!result[tag]) result[tag] = {};
    result[tag][groupName] = description;
  });
  return result;
}

function serialize(rules) {
  const nested = nestRules(rules);
  return Object.keys(nested).length === 0 ? '' : JSON.stringify(nested, null, 2);
}

function TagSection({ tagName, items, groupOptions, onUpdate, onRemove, onAdd, onRename, t }) {
  const [open, setOpen] = useState(false);

  return (
    <div
      style={{
        border: '1px solid var(--semi-color-border)',
        borderRadius: 8,
        overflow: 'hidden',
      }}
    >
      <div
        className='flex items-center justify-between cursor-pointer'
        style={{
          padding: '8px 12px',
          background: 'var(--semi-color-fill-0)',
        }}
        onClick={() => setOpen(!open)}
      >
        <div className='flex items-center gap-2'>
          {open ? <IconChevronUp size='small' /> : <IconChevronDown size='small' />}
          <Tag size='large' color='blue'>{tagName}</Tag>
          <Text type='tertiary' size='small'>
            {t('{{count}} 个分组', { count: items.length })}
          </Text>
        </div>
        <div className='flex items-center gap-1' onClick={(e) => e.stopPropagation()}>
          <Button
            icon={<IconEdit />}
            theme='borderless'
            size='small'
            onClick={(e) => { e.stopPropagation(); onRename(tagName); }}
          />
          <Popconfirm
            title={t('确定删除该标签下所有分组规则？')}
            onConfirm={(e) => {
              e.stopPropagation();
              items.forEach((item) => onRemove(item._id));
            }}
            position='topRight'
          >
            <Button
              icon={<IconDelete />}
              type='danger'
              theme='borderless'
              size='small'
              onClick={(e) => e.stopPropagation()}
            />
          </Popconfirm>
        </div>
      </div>
      <Collapsible isOpen={open} keepDOM>
        <div style={{ padding: '8px 12px' }} className='space-y-2'>
          {items.map((item) => (
            <div key={item._id} className='flex items-center gap-2'>
              <Select
                size='small'
                filter
                allowCreate
                placeholder={t('分组名')}
                optionList={groupOptions}
                value={item.groupName || undefined}
                onChange={(val) => onUpdate(item._id, 'groupName', val)}
                style={{ width: 180 }}
              />
              <Input
                size='small'
                placeholder={t('展示描述')}
                value={item.description}
                onChange={(val) => onUpdate(item._id, 'description', val)}
                style={{ flex: 1 }}
              />
              <Button
                icon={<IconDelete />}
                type='danger'
                theme='borderless'
                size='small'
                onClick={() => onRemove(item._id)}
              />
            </div>
          ))}
          <Button
            icon={<IconPlus />}
            theme='borderless'
            size='small'
            onClick={() => onAdd(tagName)}
          >
            {t('添加分组')}
          </Button>
        </div>
      </Collapsible>
    </div>
  );
}

export default function TagUsableGroupRules({ value, groupNames = [], onChange, onRenamed }) {
  const { t } = useTranslation();
  const [rules, setRules] = useState(() => flattenRules(parseJSON(value)));
  const [newTagName, setNewTagName] = useState('');
  const [renameTarget, setRenameTarget] = useState(null);

  const groupOptions = useMemo(
    () => groupNames.map((g) => ({ label: g, value: g })),
    [groupNames],
  );

  const emit = useCallback(
    (updated) => {
      setRules(updated);
      onChange(serialize(updated));
    },
    [onChange],
  );

  const updateRule = useCallback(
    (id, field, val) => {
      emit(rules.map((r) => (r._id === id ? { ...r, [field]: val } : r)));
    },
    [rules, emit],
  );

  const removeRule = useCallback(
    (id) => {
      emit(rules.filter((r) => r._id !== id));
    },
    [rules, emit],
  );

  const addRuleToTag = useCallback(
    (tag) => {
      emit([...rules, { _id: uid(), tag, groupName: '', description: '' }]);
    },
    [rules, emit],
  );

  const addNewTag = useCallback(() => {
    const name = newTagName.trim();
    if (!name) return;
    if (rules.some((r) => r.tag === name)) return;
    emit([...rules, { _id: uid(), tag: name, groupName: '', description: '' }]);
    setNewTagName('');
  }, [newTagName, rules, emit]);

  const grouped = useMemo(() => {
    const map = {};
    rules.forEach((r) => {
      if (!map[r.tag]) map[r.tag] = [];
      map[r.tag].push(r);
    });
    return Object.entries(map).map(([name, items]) => ({ name, items }));
  }, [rules]);

  return (
    <div className='space-y-2'>
      {grouped.map((group) => (
        <TagSection
          key={group.name}
          tagName={group.name}
          items={group.items}
          groupOptions={groupOptions}
          onUpdate={updateRule}
          onRemove={removeRule}
          onAdd={addRuleToTag}
          onRename={(name) => setRenameTarget(name)}
          t={t}
        />
      ))}
      <div className='mt-3 flex justify-center gap-2'>
        <Input
          size='small'
          placeholder={t('输入标签名')}
          value={newTagName}
          onChange={setNewTagName}
          onEnterPress={addNewTag}
          style={{ width: 200 }}
        />
        <Button icon={<IconPlus />} theme='outline' onClick={addNewTag}>
          {t('添加标签')}
        </Button>
      </div>
      <TagRenameModal
        visible={!!renameTarget}
        originalName={renameTarget || ''}
        onClose={() => setRenameTarget(null)}
        onSuccess={() => { setRenameTarget(null); onRenamed && onRenamed(); }}
      />
    </div>
  );
}
