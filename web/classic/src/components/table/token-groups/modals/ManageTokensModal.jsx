import { useEffect, useState } from 'react';
import {
  Modal,
  Transfer,
  Spin,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const ManageTokensModal = ({ visible, group, onClose, onSuccess }) => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [allTokens, setAllTokens] = useState([]);
  const [selectedKeys, setSelectedKeys] = useState([]);

  const loadData = async () => {
    if (!group?.id) return;
    setLoading(true);
    try {
      // Load group's current tokens
      const groupRes = await API.get(`/api/token-dept/${group.id}/tokens`);
      const groupTokenIds = new Set();
      if (groupRes.data.success) {
        (groupRes.data.data || []).forEach((tk) => groupTokenIds.add(tk.id));
      }

      // Load all user tokens (ungrouped + this group's tokens)
      const allRes = await API.get('/api/token/', {
        params: { p: 1, page_size: 1000 },
      });
      if (allRes.data.success) {
        const tokens = (allRes.data.data?.items || allRes.data.data || []).map((tk) => ({
          label: tk.name,
          value: tk.id,
          key: tk.id,
          disabled: tk.group_id && tk.group_id !== group.id,
        }));
        setAllTokens(tokens);
        setSelectedKeys([...groupTokenIds]);
      }
    } catch (e) {
      showError(e.message);
    }
    setLoading(false);
  };

  useEffect(() => {
    if (visible && group?.id) {
      loadData();
    }
  }, [visible, group?.id]);

  const handleSave = async () => {
    setSaving(true);
    try {
      const res = await API.put(`/api/token-dept/${group.id}/tokens`, {
        token_ids: selectedKeys,
      });
      const { success, message } = res.data;
      if (success) {
        showSuccess(t('操作成功完成'));
        onSuccess?.();
        onClose();
      } else {
        showError(t(message));
      }
    } catch (e) {
      showError(e.message);
    }
    setSaving(false);
  };

  return (
    <Modal
      title={`${t('管理部门令牌')} - ${group?.name || ''}`}
      visible={visible}
      onOk={handleSave}
      onCancel={onClose}
      okButtonProps={{ loading: saving }}
      width={700}
      style={{ maxHeight: '80vh' }}
    >
      <Spin spinning={loading}>
        <Transfer
          dataSource={allTokens}
          value={selectedKeys}
          onChange={(values) => setSelectedKeys(values)}
          inputProps={{ placeholder: t('搜索') }}
          style={{ width: '100%' }}
        />
      </Spin>
    </Modal>
  );
};

export default ManageTokensModal;
