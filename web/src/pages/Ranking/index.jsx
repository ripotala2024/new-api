import React, { useState, useEffect, useMemo, useCallback } from 'react';
import {
  Tabs,
  TabPane,
  RadioGroup,
  Radio,
  DatePicker,
  Select,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API } from '../../helpers/api';
import { isAdmin } from '../../helpers/utils';
import { renderQuota, renderNumber } from '../../helpers/render';
import CardTable from '../../components/common/ui/CardTable';

const { Text } = Typography;

const ADMIN_TABS = [
  { key: 'user', labelKey: '用户排行' },
  { key: 'token', labelKey: '令牌排行' },
  { key: 'group', labelKey: '分组排行' },
  { key: 'model', labelKey: '模型排行' },
  { key: 'channel', labelKey: '渠道排行' },
];

const USER_TABS = [
  { key: 'token', labelKey: '令牌排行' },
  { key: 'group', labelKey: '分组排行' },
  { key: 'model', labelKey: '模型排行' },
];

const PERIOD_OPTIONS = [
  { value: 'today', labelKey: '今日' },
  { value: 'week', labelKey: '本周' },
  { value: 'month', labelKey: '本月' },
  { value: 'last7', labelKey: '近7天' },
  { value: 'last30', labelKey: '近30天' },
  { value: 'last90', labelKey: '近90天' },
  { value: 'last180', labelKey: '近180天' },
  { value: 'all', labelKey: '全部' },
  { value: 'custom', labelKey: '自定义' },
];

const LIMIT_OPTIONS = [
  { value: 50, label: 'Top 50' },
  { value: 100, label: 'Top 100' },
  { value: 200, label: 'Top 200' },
];

// 排名 Badge 渲染
const renderRank = (index) => {
  const colors = ['#FFD700', '#C0C0C0', '#CD7F32'];
  if (index < 3) {
    return (
      <Tag
        size='small'
        shape='circle'
        style={{
          backgroundColor: colors[index],
          color: '#fff',
          fontWeight: 'bold',
          minWidth: 24,
          textAlign: 'center',
        }}
      >
        {index + 1}
      </Tag>
    );
  }
  return <Text>{index + 1}</Text>;
};

// 错误率渲染
const renderErrorRate = (val) => {
  const v = val ?? 0;
  const style = v > 10 ? { color: '#f5222d', fontWeight: 'bold' } : {};
  return <Text style={style}>{v.toFixed(1)}%</Text>;
};

export default function Ranking() {
  const { t } = useTranslation();
  const admin = isAdmin();
  const tabs = admin ? ADMIN_TABS : USER_TABS;

  const [scope, setScope] = useState(tabs[0].key);
  const [period, setPeriod] = useState('today');
  const [limit, setLimit] = useState(50);
  const [customRange, setCustomRange] = useState(null);
  const [data, setData] = useState([]);
  const [loading, setLoading] = useState(false);

  // 列定义
  const columns = useMemo(() => {
    const baseColumns = [
      {
        title: t('排名'),
        dataIndex: '_rank',
        width: 80,
        render: (_, __, index) => renderRank(index),
      },
    ];

    // 根据 scope 添加名称列
    if (scope === 'user' || scope === 'channel') {
      baseColumns.push({
        title: 'ID',
        dataIndex: 'id',
        width: 80,
      });
    }

    baseColumns.push({
      title: t('名称'),
      dataIndex: 'name',
    });

    if (scope === 'token') {
      baseColumns.push(
        {
          title: t('所属用户'),
          dataIndex: 'user_name',
        },
        {
          title: t('分组'),
          dataIndex: 'group',
        },
      );
    }

    // 公共数据列（可排序）
    baseColumns.push(
      {
        title: t('消耗金额'),
        dataIndex: 'quota',
        sorter: true,
        defaultSortOrder: 'descend',
        render: (val) => renderQuota(val),
      },
      {
        title: t('总Token'),
        dataIndex: 'total_tokens',
        sorter: true,
        render: (val) => renderNumber(val),
      },
      {
        title: t('请求次数'),
        dataIndex: 'request_count',
        sorter: true,
        render: (val) => renderNumber(val),
      },
      {
        title: t('错误次数'),
        dataIndex: 'error_count',
        sorter: true,
        render: (val) => renderNumber(val),
      },
      {
        title: t('错误率'),
        dataIndex: 'error_rate',
        sorter: true,
        render: (val) => renderErrorRate(val),
      },
      {
        title: t('平均耗时'),
        dataIndex: 'avg_use_time',
        sorter: true,
        render: (val) => `${(val ?? 0).toFixed(1)}s`,
      },
    );

    return baseColumns;
  }, [scope, admin, t]);

  // 数据请求
  const fetchData = useCallback(async () => {
    setLoading(true);
    try {
      const params = { scope, period, limit };
      if (period === 'custom' && customRange) {
        const [start, end] = customRange;
        const fmt = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
        params.start_date = fmt(start);
        params.end_date = fmt(end);
      }
      const url = admin ? '/api/log/ranking' : '/api/log/self/ranking';
      const res = await API.get(url, { params });
      if (res.data.success) {
        setData(res.data.data || []);
      }
    } catch (err) {
      console.error('Failed to fetch ranking data:', err);
    } finally {
      setLoading(false);
    }
  }, [scope, period, limit, customRange, admin]);

  useEffect(() => {
    if (period === 'custom' && !customRange) return;
    fetchData();
  }, [fetchData]);

  return (
    <div className='mt-[60px] px-2'>
      <Tabs
        type='line'
        activeKey={scope}
        onChange={(key) => setScope(key)}
        className='ranking-tabs'
        style={{ marginBottom: 8 }}
      >
        {tabs.map((tab) => (
          <TabPane tab={t(tab.labelKey)} itemKey={tab.key} key={tab.key} />
        ))}
      </Tabs>

      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', margin: '16px 0' }}>
        <RadioGroup
          type='button'
          value={period}
          onChange={(e) => setPeriod(e.target.value)}
        >
          {PERIOD_OPTIONS.map((opt) => (
            <Radio key={opt.value} value={opt.value}>
              {t(opt.labelKey)}
            </Radio>
          ))}
        </RadioGroup>

        {period === 'custom' && (
          <DatePicker
            type='dateRange'
            density='compact'
            onChange={(dates) => setCustomRange(dates)}
            style={{ width: 260 }}
          />
        )}

        <Select
          value={limit}
          onChange={setLimit}
          style={{ width: 120 }}
          optionList={LIMIT_OPTIONS}
        />
      </div>

      <CardTable
        key={scope}
        columns={columns}
        dataSource={data}
        loading={loading}
        rowKey={(record, index) => `${scope}-${index}`}
        hidePagination
      />
    </div>
  );
}
