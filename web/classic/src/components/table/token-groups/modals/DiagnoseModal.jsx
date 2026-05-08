import { useEffect, useState } from 'react';
import {
  Modal,
  Spin,
  Tag,
  Table,
  Typography,
  Empty,
  Banner,
} from '@douyinfe/semi-ui';
import {
  IllustrationSuccess,
  IllustrationSuccessDark,
} from '@douyinfe/semi-illustrations';
import { useTranslation } from 'react-i18next';
import { API, showError } from '../../../../helpers';

const { Text, Paragraph } = Typography;

const WARNING_CONFIG = {
  no_effective_models: { color: 'red', severity: 'critical' },
  empty_intersection: { color: 'red', severity: 'critical' },
  all_effective_models_unavailable: { color: 'red', severity: 'critical' },
  token_model_exceeds_dept: { color: 'orange', severity: 'warning' },
  token_no_limit_but_dept_limited: { color: 'blue', severity: 'info' },
  some_effective_models_unavailable: { color: 'orange', severity: 'warning' },
  dept_quota_exceeds_user: { color: 'orange', severity: 'warning' },
  token_quota_sum_exceeds_dept: { color: 'orange', severity: 'warning' },
};

const DiagnoseModal = ({ visible, group, onClose }) => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState(null);

  useEffect(() => {
    if (visible && group?.id) {
      loadDiagnose();
    }
    if (!visible) {
      setData(null);
    }
  }, [visible, group?.id]);

  const loadDiagnose = async () => {
    setLoading(true);
    try {
      const res = await API.get(`/api/token-dept/${group.id}/diagnose`);
      const { success, message, data: respData } = res.data;
      if (success) {
        setData(respData);
      } else {
        showError(t(message));
      }
    } catch (e) {
      showError(e.message);
    }
    setLoading(false);
  };

  const getWarningLabel = (type) => {
    const labels = {
      no_effective_models: t('令牌无可用模型'),
      empty_intersection: t('令牌与部门模型无交集'),
      all_effective_models_unavailable: t('所有有效模型在分组中不可用'),
      token_model_exceeds_dept: t('令牌模型超出部门限制'),
      token_no_limit_but_dept_limited: t('令牌未限制模型，受部门限制约束'),
      some_effective_models_unavailable: t('部分有效模型在分组中不可用'),
      dept_quota_exceeds_user: t('部门总额度超出用户额度'),
      token_quota_sum_exceeds_dept: t('令牌额度总和超出部门限额'),
    };
    return labels[type] || type;
  };

  const columns = [
    {
      title: t('令牌名称'),
      dataIndex: 'token_name',
      width: 180,
    },
    {
      title: t('所属分组'),
      dataIndex: 'token_group',
      width: 150,
      render: (text) => <Tag color='blue' size='small'>{text || '-'}</Tag>,
    },
    {
      title: t('有效模型数'),
      key: 'effective_count',
      width: 100,
      render: (_, record) => {
        const count = record.effective_models?.length || 0;
        const groupCount = record.group_available_models?.length || 0;
        const color = count === 0 ? 'red' : count < groupCount ? 'orange' : 'green';
        return <Tag color={color} size='small'>{count}</Tag>;
      },
    },
    {
      title: t('问题'),
      key: 'warnings',
      render: (_, record) => {
        if (!record.warnings?.length) {
          return <Tag color='green' size='small'>{t('正常')}</Tag>;
        }
        return (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
            {record.warnings.map((w, i) => {
              const cfg = WARNING_CONFIG[w.type] || { color: 'grey' };
              return (
                <Tag key={i} color={cfg.color} size='small'>
                  {getWarningLabel(w.type)}
                </Tag>
              );
            })}
          </div>
        );
      },
    },
  ];

  const expandRowRender = (record) => {
    if (!record.warnings?.length) return null;
    return (
      <div style={{ padding: '8px 16px' }}>
        {record.warnings.map((w, i) => (
          <div key={i} style={{ marginBottom: 8 }}>
            <Text strong>{getWarningLabel(w.type)}</Text>
            {w.models?.length > 0 && (
              <div style={{ marginTop: 4 }}>
                <Text type='tertiary'>{t('相关模型')}: </Text>
                {w.models.map((m) => (
                  <Tag key={m} size='small' style={{ marginRight: 4 }}>{m}</Tag>
                ))}
              </div>
            )}
          </div>
        ))}
        {record.effective_models?.length > 0 && (
          <div style={{ marginTop: 8 }}>
            <Text type='tertiary'>{t('有效模型列表')}: </Text>
            <div style={{ marginTop: 4 }}>
              {record.effective_models.map((m) => (
                <Tag key={m} size='small' color='green' style={{ marginRight: 4 }}>{m}</Tag>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  };

  const issueTokens = data?.token_results?.filter((r) => r.warnings?.length > 0) || [];
  const normalTokens = data?.token_results?.filter((r) => !r.warnings?.length) || [];

  return (
    <Modal
      title={`${t('部门诊断')} - ${group?.name || ''}`}
      visible={visible}
      onCancel={onClose}
      footer={null}
      width={800}
      style={{ maxHeight: '80vh' }}
    >
      <Spin spinning={loading}>
        {data && (
          <>
            {/* Dept info summary */}
            <div style={{ marginBottom: 16 }}>
              {data.dept_model_limit_enabled ? (
                <Paragraph>
                  <Text type='tertiary'>{t('部门模型限制')}: </Text>
                  {data.dept_models?.length > 0 ? (
                    data.dept_models.map((m) => (
                      <Tag key={m} size='small' color='blue' style={{ marginRight: 4 }}>{m}</Tag>
                    ))
                  ) : (
                    <Tag color='red' size='small'>{t('已启用但列表为空')}</Tag>
                  )}
                </Paragraph>
              ) : (
                <Paragraph>
                  <Text type='tertiary'>{t('部门模型限制')}: </Text>
                  <Tag color='green' size='small'>{t('未启用')}</Tag>
                </Paragraph>
              )}
            </div>

            {/* Dept-level quota warnings */}
            {data?.dept_warnings?.length > 0 && (
              <Banner
                type='warning'
                description={
                  <div>
                    {data.dept_warnings.map((w, idx) => (
                      <Tag key={idx} color={WARNING_CONFIG[w.type]?.color || 'orange'} size='small' style={{ marginRight: 8 }}>
                        {getWarningLabel(w.type)}
                      </Tag>
                    ))}
                  </div>
                }
                style={{ marginBottom: 16 }}
              />
            )}

            {/* Result summary */}
            {data.has_issues ? (
              <Banner
                type='warning'
                description={t('发现 {{count}} 个令牌存在配置问题', { count: issueTokens.length })}
                style={{ marginBottom: 16 }}
              />
            ) : (
              <Empty
                image={<IllustrationSuccess style={{ width: 100, height: 100 }} />}
                darkModeImage={<IllustrationSuccessDark style={{ width: 100, height: 100 }} />}
                description={t('所有令牌配置正常')}
                style={{ padding: 16, marginBottom: 16 }}
              />
            )}

            {/* Issue tokens table */}
            {issueTokens.length > 0 && (
              <Table
                dataSource={issueTokens}
                columns={columns}
                rowKey='token_id'
                expandedRowRender={expandRowRender}
                pagination={false}
                size='small'
                style={{ marginBottom: 16 }}
              />
            )}

            {/* Normal tokens count */}
            {normalTokens.length > 0 && data.has_issues && (
              <Paragraph type='tertiary'>
                {t('另有 {{count}} 个令牌配置正常', { count: normalTokens.length })}
              </Paragraph>
            )}
          </>
        )}
      </Spin>
    </Modal>
  );
};

export default DiagnoseModal;
