import { useState, useEffect } from 'react';
import {
  Modal,
  Spin,
  Tag,
  Typography,
  Empty,
  Banner,
  Collapse,
  List,
} from '@douyinfe/semi-ui';
import {
  IllustrationSuccess,
  IllustrationSuccessDark,
} from '@douyinfe/semi-illustrations';
import { useTranslation } from 'react-i18next';
import { API, showError } from '../../../../helpers';

const { Text } = Typography;

const ISSUE_LABELS = {
  token_model_exceeds_dept: { color: 'orange', label: '令牌模型超出部门限制' },
  token_no_limit_but_dept_limited: { color: 'blue', label: '令牌未限制模型，受部门限制约束' },
  empty_intersection: { color: 'red', label: '令牌与部门模型无交集' },
  no_effective_models: { color: 'red', label: '令牌无可用模型' },
  dept_quota_exceeds_user: { color: 'orange', label: '部门总额度超出用户额度' },
  token_quota_sum_exceeds_dept: { color: 'orange', label: '令牌额度总和超出部门限额' },
};

const DiagnoseAllModal = ({ visible, onClose }) => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState(null);

  const loadData = async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/token-dept/diagnose-all');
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

  useEffect(() => {
    if (visible) {
      loadData();
    } else {
      setData(null);
    }
  }, [visible]);

  const handleClose = () => {
    onClose();
  };

  const parseIssue = (issue) => {
    const colonIdx = issue.indexOf(':');
    if (colonIdx > 0) {
      const type = issue.substring(0, colonIdx);
      const models = issue.substring(colonIdx + 1).split(',').filter(Boolean);
      return { type, models };
    }
    return { type: issue, models: [] };
  };

  const issueDepts = (data || []).filter((d) => d.has_issues);
  const normalDepts = (data || []).filter((d) => !d.has_issues);

  return (
    <Modal
      title={t('全部检查报告')}
      visible={visible}
      onCancel={handleClose}
      footer={null}
      width={700}
      style={{ maxHeight: '80vh' }}
    >
      <Spin spinning={loading}>
        {data && (
          <>
            {issueDepts.length > 0 ? (
              <>
                <Banner
                  type='warning'
                  description={t('发现 {{count}} 个部门存在配置问题', { count: issueDepts.length })}
                  style={{ marginBottom: 16 }}
                />
                <Collapse accordion>
                  {issueDepts.map((dept) => (
                    <Collapse.Panel
                      key={dept.dept_id}
                      header={
                        <span>
                          <Text strong>{dept.dept_name}</Text>
                          <Tag color='red' size='small' style={{ marginLeft: 8 }}>
                            {dept.issue_count} {t('个问题')}
                          </Tag>
                          {dept.dept_models?.length > 0 && (
                            <Text type='tertiary' size='small' style={{ marginLeft: 8 }}>
                              {t('部门模型')}: {dept.dept_models.join(', ')}
                            </Text>
                          )}
                        </span>
                      }
                      itemKey={String(dept.dept_id)}
                    >
                      {dept.dept_issues?.length > 0 && (
                        <div style={{ marginBottom: 8 }}>
                          {dept.dept_issues.map((issue, idx) => {
                            const cfg = ISSUE_LABELS[issue] || { color: 'grey', label: issue };
                            return (
                              <Tag key={idx} color={cfg.color} size='small' style={{ marginRight: 8 }}>
                                {t(cfg.label)}
                              </Tag>
                            );
                          })}
                        </div>
                      )}
                      <List
                        size='small'
                        dataSource={dept.token_issues || []}
                        renderItem={(item) => (
                          <List.Item
                            style={{ padding: '8px 0' }}
                          >
                            <div>
                              <Text strong>{item.token_name}</Text>
                              <Tag color='blue' size='small' style={{ marginLeft: 8 }}>
                                {t('分组')}: {item.token_group || '-'}
                              </Tag>
                            </div>
                            <div style={{ marginTop: 4 }}>
                              {item.issues.map((issue, idx) => {
                                const parsed = parseIssue(issue);
                                const cfg = ISSUE_LABELS[parsed.type] || { color: 'grey', label: parsed.type };
                                return (
                                  <span key={idx} style={{ marginRight: 8 }}>
                                    <Tag color={cfg.color} size='small'>
                                      {t(cfg.label)}
                                    </Tag>
                                    {parsed.models.length > 0 && (
                                      <Text type='tertiary' size='small' style={{ marginLeft: 4 }}>
                                        {parsed.models.join(', ')}
                                      </Text>
                                    )}
                                  </span>
                                );
                              })}
                            </div>
                          </List.Item>
                        )}
                      />
                    </Collapse.Panel>
                  ))}
                </Collapse>
                {normalDepts.length > 0 && (
                  <Text type='tertiary' style={{ display: 'block', marginTop: 12 }}>
                    {t('另有 {{count}} 个部门配置正常', { count: normalDepts.length })}
                  </Text>
                )}
              </>
            ) : (
              <Empty
                image={<IllustrationSuccess style={{ width: 100, height: 100 }} />}
                darkModeImage={<IllustrationSuccessDark style={{ width: 100, height: 100 }} />}
                description={t('所有部门配置正常')}
                style={{ padding: 30 }}
              />
            )}
          </>
        )}
      </Spin>
    </Modal>
  );
};

export default DiagnoseAllModal;
