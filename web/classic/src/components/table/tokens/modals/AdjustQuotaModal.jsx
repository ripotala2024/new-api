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
  InputNumber,
  Input,
  RadioGroup,
  Radio,
  Typography,
  Banner,
  Descriptions,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import {
  API,
  showError,
  showSuccess,
  getCurrencyConfig,
  renderQuota,
  isAdmin,
} from '../../../../helpers';
import { displayAmountToQuota } from '../../../../helpers/quota';

const { Text } = Typography;

/**
 * 令牌余额调整弹窗。
 *
 * 刻意只提供「增加 / 扣减」而没有「改为某个值」：余额是并发热字段，
 * 「改为」语义必须先读当前值再写回，而读到的值在管理员填写期间就可能被扣费改变，
 * 覆盖写会把这笔扣费抹掉（少扣费）。增量语义由后端用 SQL 原子表达式落库，
 * 与并发扣费天然不冲突。
 */
const AdjustQuotaModal = ({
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
  const [mode, setMode] = useState('add');
  const [amount, setAmount] = useState(null);
  const [remark, setRemark] = useState('');
  const [saving, setSaving] = useState(false);
  const currency = getCurrencyConfig();

  useEffect(() => {
    if (visible) {
      setMode('add');
      setAmount(null);
      setRemark('');
    }
  }, [visible]);

  const submit = async () => {
    const value = displayAmountToQuota(amount || 0);
    if (value <= 0) {
      showError(t('请输入大于 0 的金额'));
      return;
    }
    if (mode === 'subtract' && value > (token?.remain_quota || 0)) {
      showError(t('扣减金额不能超过当前余额'));
      return;
    }

    setSaving(true);
    try {
      const res = await API.post(
        useAdminApi
          ? `/api/token/all/${token.id}/quota`
          : `/api/token/${token.id}/quota`,
        {
          mode,
          value,
          remark,
        },
      );
      const { success, message, data } = res.data;
      if (!success) {
        showError(message);
        return;
      }
      showSuccess(
        t('余额已调整为 {{quota}}', { quota: renderQuota(data.remain_quota) }),
      );
      onSaved && onSaved();
      onClose && onClose();
    } catch (err) {
      showError(err.message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      title={t('调整令牌余额')}
      visible={visible}
      onOk={submit}
      onCancel={onClose}
      okText={t('确定')}
      cancelText={t('取消')}
      confirmLoading={saving}
      okButtonProps={{ disabled: !amount || amount <= 0 }}
    >
      <Descriptions
        className='mb-3'
        data={[
          { key: t('令牌名称'), value: token?.name || '-' },
          {
            key: t('当前余额'),
            value: renderQuota(token?.remain_quota || 0),
          },
        ]}
      />

      <Banner
        type='info'
        closeIcon={null}
        className='mb-3'
        description={t(
          '按增量调整，不会覆盖期间发生的扣费；本次操作会记录到使用日志。',
        )}
      />

      <div className='mb-3'>
        <RadioGroup
          type='button'
          value={mode}
          onChange={(e) => setMode(e.target.value)}
        >
          <Radio value='add'>{t('增加')}</Radio>
          <Radio value='subtract'>{t('扣减')}</Radio>
        </RadioGroup>
      </div>

      <div className='mb-3'>
        <Text className='block mb-1'>{t('金额')}</Text>
        <InputNumber
          value={amount}
          onChange={setAmount}
          prefix={currency.symbol}
          placeholder={t('输入金额')}
          precision={6}
          min={0}
          step={0.000001}
          style={{ width: '100%' }}
        />
      </div>

      <div>
        <Text className='block mb-1'>{t('备注（可选）')}</Text>
        <Input
          value={remark}
          onChange={setRemark}
          placeholder={t('填写调整原因，便于日后审计')}
          maxLength={200}
        />
      </div>
    </Modal>
  );
};

export default AdjustQuotaModal;
