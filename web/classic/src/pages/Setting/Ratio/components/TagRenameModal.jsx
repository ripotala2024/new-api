import React, { useState, useEffect } from 'react';
import { Modal, Input, Spin, Typography, Banner } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const { Text } = Typography;
const RESERVED = ['default'];

export default function TagRenameModal({ visible, originalName, onClose, onSuccess }) {
  const { t } = useTranslation();
  const [newName, setNewName] = useState('');
  const [preview, setPreview] = useState(null);
  const [loading, setLoading] = useState(false);
  const [confirmLoading, setConfirmLoading] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (!visible) {
      setNewName(''); setPreview(null); setError(null);
      setLoading(false); setConfirmLoading(false);
    }
  }, [visible]);

  const trimmed = (newName || '').trim();

  const validate = () => {
    if (!trimmed) return t('新标签名不能为空');
    if (trimmed === originalName) return t('新旧标签名不能同名');
    if (RESERVED.includes(trimmed)) return t('不能改为保留标签名（default）');
    if (trimmed.length > 64) return t('新标签名长度超过限制（最多 64 字符）');
    return null;
  };

  const handlePreview = async () => {
    const v = validate();
    if (v) { setError(v); setPreview(null); return; }
    setError(null); setLoading(true);
    try {
      const res = await API.get('/api/tag/rename/preview', {
        params: { old_name: originalName, new_name: trimmed },
      });
      if (!res?.data?.success) { showError(res?.data?.message || t('预检失败')); return; }
      setPreview(res.data.data);
    } catch (e) {
      showError(e.message);
    } finally { setLoading(false); }
  };

  const handleConfirm = async () => {
    const v = validate();
    if (v) { setError(v); return; }
    setConfirmLoading(true);
    try {
      const res = await API.post('/api/tag/rename', {
        old_name: originalName, new_name: trimmed,
      });
      if (!res?.data?.success) { showError(res?.data?.message || t('改名失败')); return; }
      showSuccess(t('标签改名成功'));
      onSuccess && onSuccess();
      onClose();
    } catch (e) {
      showError(e.message);
    } finally { setConfirmLoading(false); }
  };

  const conflict = preview?.new_conflict === true;

  return (
    <Modal
      title={t('标签改名')}
      visible={visible}
      onCancel={onClose}
      onOk={handleConfirm}
      okText={t('确认改名')}
      cancelText={t('取消')}
      okButtonProps={{ disabled: !preview || conflict, loading: confirmLoading }}
    >
      <Spin spinning={loading || confirmLoading}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div>
            <Text strong>{t('原标签名')}</Text>
            <Input value={originalName} disabled style={{ marginTop: 4 }} />
          </div>
          <div>
            <Text strong>{t('新标签名')}</Text>
            <Input
              value={newName}
              onChange={(val) => { setNewName(val); setPreview(null); setError(null); }}
              onBlur={handlePreview}
              placeholder={t('输入新标签名')}
              style={{ marginTop: 4 }}
            />
            {error && (
              <div style={{ color: 'var(--semi-color-danger)', fontSize: 12, marginTop: 4 }}>
                {error}
              </div>
            )}
          </div>
          {conflict && (
            <Banner type='danger' description={t('新标签名已存在，请换一个名称')} />
          )}
          {preview && !conflict && (
            <Banner
              type='info'
              description={t('将同步更新 {{count}} 个用户的标签', { count: preview.affected_users })}
            />
          )}
        </div>
      </Spin>
    </Modal>
  );
}
