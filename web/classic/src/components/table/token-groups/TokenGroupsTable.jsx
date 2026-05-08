import { useState, useEffect, useCallback, useMemo } from 'react';
import {
  Button,
  Table,
  Tag,
  Progress,
  Space,
  Modal,
  Empty,
  Popover,
  Typography,
} from '@douyinfe/semi-ui';
import { IconPlus, IconShield } from '@douyinfe/semi-icons';
import {
  IllustrationNoResult,
  IllustrationNoResultDark,
} from '@douyinfe/semi-illustrations';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess, renderQuota } from '../../../helpers';
import EditTokenGroupModal from './modals/EditTokenGroupModal';
import ManageTokensModal from './modals/ManageTokensModal';
import DiagnoseModal from './modals/DiagnoseModal';
import DiagnoseAllModal from './modals/DiagnoseAllModal';

const { Paragraph } = Typography;

const getProgressColor = (pct) => {
  if (pct >= 90) return 'var(--semi-color-danger)';
  if (pct >= 70) return 'var(--semi-color-warning)';
  return undefined;
};

const TokenGroupsTable = () => {
  const { t } = useTranslation();
  const [groups, setGroups] = useState([]);
  const [loading, setLoading] = useState(false);
  const [activePage, setActivePage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [total, setTotal] = useState(0);

  const [editVisible, setEditVisible] = useState(false);
  const [editingGroup, setEditingGroup] = useState({});
  const [manageVisible, setManageVisible] = useState(false);
  const [managingGroup, setManagingGroup] = useState({});
  const [diagnoseVisible, setDiagnoseVisible] = useState(false);
  const [diagnosingGroup, setDiagnosingGroup] = useState({});
  const [diagnoseAllVisible, setDiagnoseAllVisible] = useState(false);

  const loadGroups = useCallback(async (page, size) => {
    setLoading(true);
    try {
      const res = await API.get('/api/token-dept/', {
        params: { p: page || 1, page_size: size || 10 },
      });
      const { success, message, data } = res.data;
      if (success) {
        setGroups(data.items || []);
        setTotal(data.total || 0);
      } else {
        showError(t(message));
      }
    } catch (e) {
      showError(e.message);
    }
    setLoading(false);
  }, [t]);

  useEffect(() => {
    loadGroups(activePage, pageSize);
  }, [activePage, pageSize, loadGroups]);

  const refresh = () => loadGroups(activePage, pageSize);

  const handleDelete = (record) => {
    Modal.confirm({
      title: t('删除部门'),
      content: t('确认删除该部门？删除后部门内令牌将变为无部门状态。'),
      onOk: async () => {
        try {
          const res = await API.delete(`/api/token-dept/${record.id}`);
          const { success, message } = res.data;
          if (success) {
            showSuccess(t('操作成功完成'));
            refresh();
          } else {
            showError(t(message));
          }
        } catch (e) {
          showError(e.message);
        }
      },
    });
  };

  const columns = useMemo(() => [
    {
      title: t('部门名称'),
      dataIndex: 'name',
    },
    {
      title: t('额度上限'),
      dataIndex: 'quota_limit',
      render: (text, record) => {
        if (record.quota_limit === 0) {
          return <Tag color='white' shape='circle'>{t('无限额度')}</Tag>;
        }
        return renderQuota(text);
      },
    },
    {
      title: t('已用额度'),
      dataIndex: 'used_quota',
      render: (text) => renderQuota(text || 0),
    },
    {
      title: t('使用率'),
      key: 'usage',
      render: (_, record) => {
        if (record.quota_limit === 0) {
          return <Tag color='white' shape='circle'>{t('无限额度')}</Tag>;
        }
        const used = parseInt(record.used_quota) || 0;
        const max = parseInt(record.quota_limit) || 0;
        const pct = max > 0 ? (used / max) * 100 : 0;
        const popoverContent = (
          <div className='text-xs p-2'>
            <Paragraph>{t('已用额度')}: {renderQuota(used)}</Paragraph>
            <Paragraph>{t('额度上限')}: {renderQuota(max)}</Paragraph>
          </div>
        );
        return (
          <Popover content={popoverContent} position='top'>
            <Progress
              percent={Math.min(pct, 100)}
              stroke={getProgressColor(pct)}
              format={() => `${pct.toFixed(0)}%`}
              style={{ width: 100 }}
              aria-label='usage'
            />
          </Popover>
        );
      },
    },
    {
      title: t('模型限制'),
      dataIndex: 'model_limits',
      render: (text, record) => {
        if (!record.model_limits_enabled || !text) {
          return <Tag color='white' shape='circle'>{t('无限制')}</Tag>;
        }
        const models = text.split(',').filter(Boolean);
        return (
          <Tag color='blue' shape='circle'>
            {models.length} {t('个模型')}
          </Tag>
        );
      },
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      render: (text) => {
        return text === 1
          ? <Tag color='green' shape='circle'>{t('已启用')}</Tag>
          : <Tag color='red' shape='circle'>{t('已禁用')}</Tag>;
      },
    },
    {
      title: t('Token数量'),
      dataIndex: 'token_count',
      render: (text) => text || 0,
    },
    {
      title: '',
      dataIndex: 'operate',
      fixed: 'right',
      render: (_, record) => (
        <Space>
          <Button
            type='tertiary'
            size='small'
            onClick={() => {
              setEditingGroup(record);
              setEditVisible(true);
            }}
          >
            {t('编辑')}
          </Button>
          <Button
            type='tertiary'
            size='small'
            onClick={() => {
              setManagingGroup(record);
              setManageVisible(true);
            }}
          >
            {t('管理部门令牌')}
          </Button>
          <Button
            type='tertiary'
            size='small'
            onClick={() => {
              setDiagnosingGroup(record);
              setDiagnoseVisible(true);
            }}
          >
            {t('诊断')}
          </Button>
          <Button
            type='danger'
            size='small'
            onClick={() => handleDelete(record)}
          >
            {t('删除')}
          </Button>
        </Space>
      ),
    },
  ], [t, handleDelete]);

  return (
    <>
      <div className='mb-4' style={{ display: 'flex', gap: 8 }}>
        <Button
          theme='solid'
          type='primary'
          icon={<IconPlus />}
          onClick={() => {
            setEditingGroup({});
            setEditVisible(true);
          }}
        >
          {t('新建部门')}
        </Button>
        <Button
          theme='light'
          type='tertiary'
          icon={<IconShield />}
          onClick={() => setDiagnoseAllVisible(true)}
        >
          {t('全部检查')}
        </Button>
      </div>

      <Table
        columns={columns}
        dataSource={groups}
        rowKey='id'
        loading={loading}
        pagination={{
          currentPage: activePage,
          pageSize,
          total,
          onPageChange: setActivePage,
          onPageSizeChange: (size) => {
            setPageSize(size);
            setActivePage(1);
          },
        }}
        empty={
          <Empty
            image={<IllustrationNoResult style={{ width: 150, height: 150 }} />}
            darkModeImage={
              <IllustrationNoResultDark style={{ width: 150, height: 150 }} />
            }
            description={t('搜索无结果')}
            style={{ padding: 30 }}
          />
        }
        className='rounded-xl overflow-hidden'
        size='middle'
      />

      <EditTokenGroupModal
        visible={editVisible}
        group={editingGroup}
        onClose={() => {
          setEditVisible(false);
          setEditingGroup({});
        }}
        onSuccess={refresh}
      />

      <ManageTokensModal
        visible={manageVisible}
        group={managingGroup}
        onClose={() => {
          setManageVisible(false);
          setManagingGroup({});
        }}
        onSuccess={refresh}
      />

      <DiagnoseModal
        visible={diagnoseVisible}
        group={diagnosingGroup}
        onClose={() => {
          setDiagnoseVisible(false);
          setDiagnosingGroup({});
        }}
      />

      <DiagnoseAllModal
        visible={diagnoseAllVisible}
        onClose={() => setDiagnoseAllVisible(false)}
      />
    </>
  );
};

export default TokenGroupsTable;
