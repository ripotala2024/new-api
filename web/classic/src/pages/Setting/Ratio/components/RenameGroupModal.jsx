import React, { useState, useEffect, useMemo } from 'react';
import {
  Modal,
  Input,
  Button,
  Spin,
  Typography,
  Banner,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const { Text } = Typography;

const RESERVED = ['default', 'auto'];

function clientValidate(t, originalName, newName) {
  const trimmed = (newName || '').trim();
  if (!trimmed) return t('New group name is required');
  if (trimmed === originalName) return t('New name equals original');
  if (RESERVED.includes(trimmed)) return t('Cannot rename to reserved group');
  if (RESERVED.includes(originalName)) return t('Cannot rename reserved group');
  if (trimmed.includes(',')) return t('Group name cannot contain comma');
  if (trimmed.length > 64) return t('Name too long (max 64)');
  return null;
}

export default function RenameGroupModal({
  visible,
  originalName,
  onClose,
  onSuccess,
}) {
  const { t } = useTranslation();
  const [newName, setNewName] = useState('');
  const [preview, setPreview] = useState(null);
  const [loading, setLoading] = useState(false);
  const [confirmLoading, setConfirmLoading] = useState(false);
  const [validationError, setValidationError] = useState(null);

  useEffect(() => {
    if (!visible) {
      setNewName('');
      setPreview(null);
      setValidationError(null);
      setLoading(false);
      setConfirmLoading(false);
    }
  }, [visible]);

  const trimmedNewName = (newName || '').trim();

  const previewBlocked = useMemo(() => {
    if (!preview) return false;
    const v = preview.validation || {};
    return (
      v.name_format_valid === false ||
      v.is_reserved === true ||
      v.new_conflict === true
    );
  }, [preview]);

  const handlePreview = async () => {
    const err = clientValidate(t, originalName, newName);
    if (err) {
      setValidationError(err);
      setPreview(null);
      return;
    }
    setValidationError(null);
    setLoading(true);
    try {
      const res = await API.get('/api/group/rename/preview', {
        params: { old_name: originalName, new_name: trimmedNewName },
      });
      if (!res?.data?.success) {
        showError(res?.data?.message || t('preview failed'));
        return;
      }
      setPreview(res.data.data);
    } catch (e) {
      showError(e?.message || t('preview failed'));
    } finally {
      setLoading(false);
    }
  };

  const handleConfirm = async () => {
    if (!preview || previewBlocked) return;
    setConfirmLoading(true);
    try {
      const res = await API.post('/api/group/rename', {
        old_name: originalName,
        new_name: trimmedNewName,
        dry_run: false,
      });
      if (!res?.data?.success) {
        showError(res?.data?.message || t('rename failed'));
        return;
      }
      const d = res.data.data || {};
      showSuccess(
        t('Rename succeeded. Affected tokens: {{tokens}}', {
          tokens: d.tokens ?? 0,
          users: d.users ?? 0,
          channels: d.channels ?? 0,
        }),
      );
      onSuccess && onSuccess(d);
      onClose && onClose();
    } catch (e) {
      showError(e?.message || t('rename failed'));
    } finally {
      setConfirmLoading(false);
    }
  };

  const renderValidation = () => {
    if (!preview) return null;
    const v = preview.validation || {};
    const messages = [];
    if (v.name_format_valid === false) {
      messages.push({
        type: 'danger',
        msg: t('Group name format invalid'),
      });
    }
    if (v.is_reserved === true) {
      messages.push({
        type: 'danger',
        msg: t('Cannot rename to reserved group'),
      });
    }
    if (v.new_conflict === true) {
      messages.push({
        type: 'danger',
        msg: t('New name conflicts with existing group'),
      });
    }
    if (v.old_exists === false) {
      messages.push({
        type: 'warning',
        msg: t('Original group does not exist in any storage'),
      });
    }
    if (messages.length === 0) return null;
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        {messages.map((m, idx) => (
          <Banner
            key={idx}
            type={m.type}
            description={m.msg}
            closeIcon={null}
            fullMode={false}
          />
        ))}
      </div>
    );
  };

  const renderAffected = () => {
    if (!preview || previewBlocked) return null;
    const a = preview.affected || {};
    const opts = (a.options || []).join(', ') || '—';
    return (
      <div
        style={{
          border: '1px solid var(--semi-color-border)',
          borderRadius: 4,
          padding: 12,
        }}
      >
        <div style={{ fontWeight: 500, marginBottom: 6 }}>
          {t('Impact preview')}
        </div>
        <div>{t('Affected tokens: {{count}}', { count: a.tokens ?? 0 })}</div>
        <div>{t('Affected users: {{count}}', { count: a.users ?? 0 })}</div>
        <div>{t('Affected channels: {{count}}', { count: a.channels ?? 0 })}</div>
        <div>{t('Affected abilities: {{count}}', { count: a.abilities ?? 0 })}</div>
        <div>{t('Affected options: {{names}}', { names: opts })}</div>
      </div>
    );
  };

  const showConfirm = preview && !previewBlocked;

  return (
    <Modal
      title={t('Rename group')}
      visible={visible}
      onCancel={confirmLoading ? undefined : onClose}
      maskClosable={false}
      footer={
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <Button onClick={onClose} disabled={confirmLoading}>
            {t('Cancel')}
          </Button>
          <Button
            theme='solid'
            onClick={handlePreview}
            loading={loading}
            disabled={confirmLoading}
          >
            {t('Preview impact')}
          </Button>
          <Button
            theme='solid'
            type='warning'
            onClick={handleConfirm}
            loading={confirmLoading}
            disabled={!showConfirm || loading}
          >
            {t('Confirm rename')}
          </Button>
        </div>
      }
    >
      <Spin spinning={loading || confirmLoading}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div>
            <Text strong>{t('Original group name')}</Text>
            <Input value={originalName} disabled style={{ marginTop: 4 }} />
          </div>
          <div>
            <Text strong>{t('New group name')}</Text>
            <Input
              value={newName}
              onChange={(v) => {
                setNewName(v);
                setPreview(null);
                setValidationError(null);
              }}
              placeholder={t('New group name')}
              style={{ marginTop: 4 }}
            />
            {validationError && (
              <div
                style={{
                  color: 'var(--semi-color-danger)',
                  fontSize: 12,
                  marginTop: 4,
                }}
              >
                {validationError}
              </div>
            )}
          </div>
          {renderValidation()}
          {renderAffected()}
        </div>
      </Spin>
    </Modal>
  );
}
