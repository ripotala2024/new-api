import { useEffect, useState, useRef } from 'react';
import {
  SideSheet,
  Form,
  Button,
  Space,
  Tag,
  Typography,
  Spin,
} from '@douyinfe/semi-ui';
import { IconSave, IconClose } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import {
  API,
  showError,
  showSuccess,
  renderQuotaWithPrompt,
  getModelCategories,
  selectFilter,
} from '../../../../helpers';
import { useIsMobile } from '../../../../hooks/common/useIsMobile';

const { Title } = Typography;

const EditTokenGroupModal = ({ visible, group, onClose, onSuccess }) => {
  const { t } = useTranslation();
  const isMobile = useIsMobile();
  const formApiRef = useRef(null);
  const [loading, setLoading] = useState(false);
  const [models, setModels] = useState([]);
  const isEdit = !!group?.id;

  const getInitValues = () => ({
    name: '',
    max_quota: 0,
    unlimited_quota: false,
    model_limits_enabled: false,
    model_limits: [],
    status: 1,
  });

  const loadModels = async () => {
    try {
      const res = await API.get('/api/user/models');
      const { success, data } = res.data;
      if (success) {
        const categories = getModelCategories(t);
        setModels(
          data.map((model) => {
            let icon = null;
            for (const [key, category] of Object.entries(categories)) {
              if (key !== 'all' && category.filter({ model_name: model })) {
                icon = category.icon;
                break;
              }
            }
            return {
              label: (
                <span className='flex items-center gap-1'>
                  {icon}
                  {model}
                </span>
              ),
              value: model,
            };
          }),
        );
      }
    } catch (_) {}
  };

  useEffect(() => {
    if (visible) {
      loadModels();
      if (isEdit) {
        const vals = { ...group };
        vals.unlimited_quota = vals.quota_limit === 0;
        vals.max_quota = vals.quota_limit || 0;
        vals.status = vals.status === 1;
        if (vals.model_limits) {
          vals.model_limits = vals.model_limits.split(',').filter(Boolean);
          vals.model_limits_enabled = vals.model_limits.length > 0;
        } else {
          vals.model_limits = [];
        }
        formApiRef.current?.setValues(vals);
      } else {
        formApiRef.current?.setValues(getInitValues());
      }
    }
  }, [visible, group?.id]);

  const submit = async (values) => {
    setLoading(true);
    try {
      const payload = { ...values };
      payload.quota_limit = payload.unlimited_quota ? 0 : (parseInt(payload.max_quota) || 0);
      delete payload.max_quota;
      delete payload.unlimited_quota;
      payload.model_limits = (payload.model_limits || []).join(',');
      payload.model_limits_enabled = payload.model_limits.length > 0;
      payload.status = payload.status ? 1 : 0;

      let res;
      if (isEdit) {
        res = await API.put('/api/token-dept/', { ...payload, id: group.id });
      } else {
        res = await API.post('/api/token-dept/', payload);
      }
      const { success, message } = res.data;
      if (success) {
        showSuccess(t(isEdit ? '操作成功完成' : '操作成功完成'));
        onSuccess?.();
        onClose();
      } else {
        showError(t(message));
      }
    } catch (e) {
      showError(e.message);
    }
    setLoading(false);
  };

  return (
    <SideSheet
      placement='right'
      title={
        <Space>
          <Tag color={isEdit ? 'blue' : 'green'} shape='circle'>
            {isEdit ? t('更新') : t('新建')}
          </Tag>
          <Title heading={4} className='m-0'>
            {isEdit ? t('编辑部门') : t('创建部门')}
          </Title>
        </Space>
      }
      visible={visible}
      width={isMobile ? '100%' : 500}
      bodyStyle={{ padding: '16px' }}
      footer={
        <div className='flex justify-end'>
          <Space>
            <Button
              theme='solid'
              icon={<IconSave />}
              loading={loading}
              onClick={() => formApiRef.current?.submitForm()}
            >
              {t('提交')}
            </Button>
            <Button
              theme='light'
              type='primary'
              icon={<IconClose />}
              onClick={onClose}
            >
              {t('取消')}
            </Button>
          </Space>
        </div>
      }
      closeIcon={null}
      onCancel={onClose}
    >
      <Spin spinning={loading}>
        <Form
          initValues={getInitValues()}
          getFormApi={(api) => (formApiRef.current = api)}
          onSubmit={submit}
        >
          {({ values }) => (
            <>
              <Form.Input
                field='name'
                label={t('部门名称')}
                placeholder={t('请输入名称')}
                rules={[{ required: true, message: t('请输入名称') }]}
                showClear
              />
              <Form.Switch
                field='unlimited_quota'
                label={t('无限额度')}
                size='default'
              />
              {!values.unlimited_quota && (
                <Form.AutoComplete
                  field='max_quota'
                  label={t('额度上限')}
                  placeholder={t('请输入额度')}
                  type='number'
                  extraText={renderQuotaWithPrompt(values.max_quota)}
                  rules={[{ required: true, message: t('请输入额度') }]}
                  data={[
                    { value: 500000, label: '1$' },
                    { value: 5000000, label: '10$' },
                    { value: 25000000, label: '50$' },
                    { value: 50000000, label: '100$' },
                    { value: 250000000, label: '500$' },
                    { value: 500000000, label: '1000$' },
                  ]}
                />
              )}
              <Form.Select
                field='model_limits'
                label={t('模型限制列表')}
                placeholder={t('请选择该令牌支持的模型，留空支持所有模型')}
                multiple
                optionList={models}
                filter={selectFilter}
                autoClearSearchValue={false}
                searchPosition='dropdown'
                showClear
                style={{ width: '100%' }}
              />
              <Form.Switch
                field='status'
                label={t('状态')}
                size='default'
                checkedText={t('已启用')}
                uncheckedText={t('已禁用')}
              />
            </>
          )}
        </Form>
      </Spin>
    </SideSheet>
  );
};

export default EditTokenGroupModal;
