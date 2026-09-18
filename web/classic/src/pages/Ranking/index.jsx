import React, { useState, useEffect, useMemo, useCallback } from 'react';
import {
  Tabs,
  TabPane,
  RadioGroup,
  Radio,
  DatePicker,
  Select,
  Input,
  Tag,
  Button,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import dayjs from 'dayjs';
import { API } from '../../helpers/api';
import { isAdmin, showError } from '../../helpers/utils';
import { renderQuota, renderNumber } from '../../helpers/render';
import { DATE_RANGE_PRESETS } from '../../constants/console.constants';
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

// value=0 表示「不限」：与其他档位同为一个筛选条件，只是不限条数，
// 返回当前筛选条件下的全部聚合行。
const LIMIT_OPTIONS = [
  { value: 50, label: 'Top 50' },
  { value: 100, label: 'Top 100' },
  { value: 200, label: 'Top 200' },
  { value: 0, labelKey: '不限' },
];

// 支持服务端用户名筛选与导出的维度。
// 用户排行不在内：它本身按用户分组，服务端用户名筛选等价于已有的本地「搜索名称」。
const USER_FILTER_SCOPES = ['token', 'group', 'model', 'channel'];

const ERROR_RATE_OPTIONS = [
  { value: 0, labelKey: '不限' },
  { value: 5, label: '>5%' },
  { value: 10, label: '>10%' },
  { value: 20, label: '>20%' },
  { value: 50, label: '>50%' },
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

// 可折叠列标题渲染（展开按钮独立，不阻止排序事件冒泡）
const ExpandableTitle = ({ title, expanded, onToggle }) => (
  <span style={{ whiteSpace: 'nowrap' }}>
    {title}{' '}
    <span
      role="button"
      tabIndex={0}
      style={{ cursor: 'pointer', userSelect: 'none', fontSize: '0.8em' }}
      onClick={(e) => { e.stopPropagation(); onToggle(); }}
      onKeyDown={(e) => { if (e.key === 'Enter') { e.stopPropagation(); onToggle(); } }}
    >
      {expanded ? '▲' : '▼'}
    </span>
  </span>
);

// 自定义时间范围的传参格式（YYYY-MM-DD HH:mm:ss）。查询与导出必须共用，
// 否则两者的时间区间会错开，导出结果与页面对不上。
//
// 秒级精度按用户选定值原样传给后端：起止都是字面值，不隐式补到当日
// 00:00:00 / 23:59:59，与使用日志页的 dateTimeRange 口径一致。
const pad2 = (n) => String(n).padStart(2, '0');

const fmtRangeDate = (d) =>
  `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ` +
  `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;

// 切到「自定义」时的默认区间：当天 00:00:00 - 23:59:59。
// 不给默认值时选择器为空，用户必须把起止的时、分、秒六个位逐个点满才能出数据。
const defaultCustomRange = () => [
  dayjs().startOf('day').toDate(),
  dayjs().endOf('day').toDate(),
];

// 错误数渲染（非零红色）
const renderErrorNumber = (val) => {
  const v = val ?? 0;
  if (v > 0) {
    return <Text style={{ color: '#f5222d' }}>{renderNumber(v)}</Text>;
  }
  return renderNumber(v);
};

export default function Ranking() {
  const { t } = useTranslation();
  const admin = isAdmin();
  const tabs = admin ? ADMIN_TABS : USER_TABS;

  const [scope, setScope] = useState(tabs[0].key);
  const [period, setPeriod] = useState('today');
  const [limit, setLimit] = useState(50);
  // customRange 只在点「确定」时更新（见下方 DatePicker 的 onConfirm）。
  // 不接 onChange：dateTimeRange 的 onChange 在起止都有值后，每改一个时/分/秒
  // 位都会重新触发一次，会把排行查询打成六连发（禅道 #17087）。
  const [customRange, setCustomRange] = useState(defaultCustomRange);
  const [data, setData] = useState([]);
  const [loading, setLoading] = useState(false);
  const [showTokenDetail, setShowTokenDetail] = useState(false);
  const [showErrorDetail, setShowErrorDetail] = useState(false);
  const [filterName, setFilterName] = useState('');
  const [filterErrorRate, setFilterErrorRate] = useState(0);
  const [filterMinQuota, setFilterMinQuota] = useState('');
  const [filterMinRequests, setFilterMinRequests] = useState('');
  // usernameInput 是受控输入值，filterUsername 才是查询条件。
  // 二者分离是刻意的：排行是服务端聚合查询，且并发被 RankingMaxConcurrent
  // 限制为 2，逐字符（含防抖后的每次停顿）触发会把信号量打满导致页面卡顿。
  // 仅回车 / 失焦时同步，不要改成受控即时查询或加防抖。
  // 注意这与相邻的「搜索名称」不同——后者是纯本地过滤，即时生效。
  const [usernameInput, setUsernameInput] = useState('');
  const [filterUsername, setFilterUsername] = useState('');
  const [exporting, setExporting] = useState(false);

  // 切换维度时清掉用户名筛选：用户/模型/渠道维度不支持该筛选，
  // 残留的值会让用户以为筛选仍然生效。
  useEffect(() => {
    if (!USER_FILTER_SCOPES.includes(scope)) {
      setUsernameInput('');
      setFilterUsername('');
    }
  }, [scope]);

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

    // 消耗金额
    baseColumns.push({
      title: t('消耗金额'),
      dataIndex: 'quota',
      sorter: (a, b) => (a.quota ?? 0) - (b.quota ?? 0),
      defaultSortOrder: 'descend',
      render: (val) => renderQuota(val),
    });

    // 原价金额刻意不作为表格列：需求方定为仅在 CSV 导出中提供，
    // 页面表格列数已多，不再加宽。接口仍会返回 original_quota。

    // 总 Token（可折叠展开细分）
    baseColumns.push({
      title: (
        <ExpandableTitle
          title={t('总Token')}
          expanded={showTokenDetail}
          onToggle={() => setShowTokenDetail((v) => !v)}
        />
      ),
      dataIndex: 'total_tokens',
      sorter: (a, b) => (a.total_tokens ?? 0) - (b.total_tokens ?? 0),
      render: (val) => renderNumber(val),
    });

    // Token 细分列（展开时显示）
    if (showTokenDetail) {
      baseColumns.push(
        {
          title: t('输入Token'),
          dataIndex: 'prompt_tokens',
          sorter: (a, b) => (a.prompt_tokens ?? 0) - (b.prompt_tokens ?? 0),
          render: (val) => renderNumber(val),
        },
        {
          title: t('输出Token'),
          dataIndex: 'completion_tokens',
          sorter: (a, b) => (a.completion_tokens ?? 0) - (b.completion_tokens ?? 0),
          render: (val) => renderNumber(val),
        },
        {
          title: t('缓存读取'),
          dataIndex: 'cache_tokens',
          sorter: (a, b) => (a.cache_tokens ?? 0) - (b.cache_tokens ?? 0),
          render: (val) => renderNumber(val),
        },
        {
          title: t('缓存创建'),
          dataIndex: 'cache_creation_tokens',
          sorter: (a, b) => (a.cache_creation_tokens ?? 0) - (b.cache_creation_tokens ?? 0),
          render: (val) => renderNumber(val),
        },
      );
    }

    // 请求次数
    baseColumns.push({
      title: t('请求次数'),
      dataIndex: 'request_count',
      sorter: (a, b) => (a.request_count ?? 0) - (b.request_count ?? 0),
      render: (val) => renderNumber(val),
    });

    // 错误次数（所有维度可折叠展开细分）
    baseColumns.push({
      title: (
        <ExpandableTitle
          title={t('错误次数')}
          expanded={showErrorDetail}
          onToggle={() => setShowErrorDetail((v) => !v)}
        />
      ),
      dataIndex: 'error_count',
      sorter: (a, b) => (a.error_count ?? 0) - (b.error_count ?? 0),
      render: (val) => renderNumber(val),
    });

    if (showErrorDetail) {
      baseColumns.push(
        {
          title: t('重试成功'),
          dataIndex: 'retry_success_count',
          sorter: (a, b) => (a.retry_success_count ?? 0) - (b.retry_success_count ?? 0),
          render: (val) => renderNumber(val),
        },
        {
          title: t('重试失败'),
          dataIndex: 'retry_failed_count',
          sorter: (a, b) => (a.retry_failed_count ?? 0) - (b.retry_failed_count ?? 0),
          render: (val) => renderErrorNumber(val),
        },
        {
          title: t('直接错误'),
          dataIndex: 'direct_error_count',
          sorter: (a, b) => (a.direct_error_count ?? 0) - (b.direct_error_count ?? 0),
          render: (val) => renderErrorNumber(val),
        },
      );
    }

    // 错误率 + 平均耗时
    baseColumns.push(
      {
        title: t('错误率'),
        dataIndex: 'error_rate',
        sorter: (a, b) => (a.error_rate ?? 0) - (b.error_rate ?? 0),
        render: (val) => renderErrorRate(val),
      },
      {
        title: t('平均耗时'),
        dataIndex: 'avg_use_time',
        sorter: (a, b) => (a.avg_use_time ?? 0) - (b.avg_use_time ?? 0),
        render: (val) => `${(val ?? 0).toFixed(1)}s`,
      },
    );

    return baseColumns;
  }, [scope, admin, t, showTokenDetail, showErrorDetail]);

  // 本地过滤
  const filteredData = useMemo(() => {
    let result = data;
    if (filterName) {
      const keyword = filterName.toLowerCase();
      result = result.filter((r) => (r.name ?? '').toLowerCase().includes(keyword));
    }
    if (filterErrorRate > 0) {
      result = result.filter((r) => (r.error_rate ?? 0) > filterErrorRate);
    }
    if (filterMinQuota !== '') {
      const minQ = parseFloat(filterMinQuota);
      if (!isNaN(minQ)) {
        result = result.filter((r) => (r.quota ?? 0) >= minQ * 500000);
      }
    }
    if (filterMinRequests !== '') {
      const minR = parseInt(filterMinRequests, 10);
      if (!isNaN(minR)) {
        result = result.filter((r) => (r.request_count ?? 0) >= minR);
      }
    }
    return result;
  }, [data, filterName, filterErrorRate, filterMinQuota, filterMinRequests]);

  // 清空选择器时会回传空数组，它是 truthy，直接判 customRange
  // 会漏放行一个不带时间参数的 custom 请求，后端只能退化到「今日」——
  // 页面显示自定义区间、数据却是今日的静默错。
  const hasCustomRange =
    Array.isArray(customRange) &&
    customRange.length === 2 &&
    customRange[0] instanceof Date &&
    customRange[1] instanceof Date;

  // 查询参数（查询与导出共用，保证两者口径一致）
  const buildQueryParams = useCallback(() => {
    const params = { scope, period, limit };
    if (period === 'custom' && hasCustomRange) {
      const [start, end] = customRange;
      params.start_date = fmtRangeDate(start);
      params.end_date = fmtRangeDate(end);
    }
    // 用户名筛选走服务端：本地过滤只能筛已返回的 Top N，
    // 想找的用户排不进 Top N 时会得到空结果。
    // 仅管理员可用——普通用户接口恒按自身 userId 限定，传了也会被忽略。
    if (admin && USER_FILTER_SCOPES.includes(scope) && filterUsername.trim()) {
      params.username = filterUsername.trim();
    }
    return params;
  }, [scope, period, limit, customRange, hasCustomRange, admin, filterUsername]);

  // 数据请求
  const fetchData = useCallback(async () => {
    setLoading(true);
    try {
      const url = admin ? '/api/log/ranking' : '/api/log/self/ranking';
      const res = await API.get(url, { params: buildQueryParams() });
      if (res.data.success) {
        setData(res.data.data || []);
      }
    } catch (err) {
      console.error('Failed to fetch ranking data:', err);
    } finally {
      setLoading(false);
    }
  }, [admin, buildQueryParams]);

  useEffect(() => {
    // 自定义区间被清空时不发请求：否则后端拿不到时间参数会退化到「今日」
    if (period === 'custom' && !hasCustomRange) return;
    fetchData();
  }, [fetchData, period, hasCustomRange]);

  // 切到「自定义」时把区间重置为当天全天：上次清空过的话这里要把默认值补回来，
  // 否则切过去是空区间、不发请求，页面停在旧数据上。
  const handlePeriodChange = (next) => {
    if (next === 'custom' && !hasCustomRange) {
      setCustomRange(defaultCustomRange());
    }
    setPeriod(next);
  };

  // 导出 CSV。后端固定导出当前筛选条件下的全量行，不受 Top 档位截断，
  // 因此这里不传 limit。
  const handleExport = async () => {
    if (exporting) return;
    setExporting(true);
    try {
      const { limit: _ignored, ...params } = buildQueryParams();
      const res = await API.get('/api/log/ranking/export', {
        params,
        responseType: 'blob',
      });
      const blob = new Blob([res.data], { type: 'text/csv; charset=utf-8' });
      const downloadUrl = window.URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = downloadUrl;
      // 带上维度：四个维度都可导出，同名文件下载到一起无法区分
      link.download = `ranking_${scope}_export.csv`;
      document.body.appendChild(link);
      link.click();
      document.body.removeChild(link);
      window.URL.revokeObjectURL(downloadUrl);
    } catch (err) {
      showError(err.message || t('导出失败'));
    } finally {
      setExporting(false);
    }
  };

  const canExport = admin && USER_FILTER_SCOPES.includes(scope);

  return (
    <div className='mt-[60px] px-2'>
      <Tabs
        type='line'
        activeKey={scope}
        onChange={(key) => {
          setScope(key);
          setFilterName('');
          setFilterErrorRate(0);
          setFilterMinQuota('');
          setFilterMinRequests('');
        }}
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
          onChange={(e) => handlePeriodChange(e.target.value)}
        >
          {PERIOD_OPTIONS.map((opt) => (
            <Radio key={opt.value} value={opt.value}>
              {t(opt.labelKey)}
            </Radio>
          ))}
        </RadioGroup>

        {period === 'custom' && (
          <DatePicker
            type='dateTimeRange'
            density='compact'
            showClear
            needConfirm
            placeholder={[t('开始时间'), t('结束时间')]}
            defaultValue={customRange ?? undefined}
            presets={DATE_RANGE_PRESETS.map((preset) => ({
              text: t(preset.text),
              start: preset.start(),
              end: preset.end(),
            }))}
            onConfirm={(dates) => setCustomRange(dates)}
            onClear={() => setCustomRange(null)}
            style={{ width: 380 }}
          />
        )}

        <Select
          value={limit}
          onChange={setLimit}
          style={{ width: 120 }}
          optionList={LIMIT_OPTIONS.map((o) => ({
            value: o.value,
            label: o.label || t(o.labelKey),
          }))}
        />

        {canExport && (
          <Button onClick={handleExport} loading={exporting}>
            {t('导出CSV')}
          </Button>
        )}
      </div>

      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', marginBottom: 16 }}>
        <Input
          prefix={t('搜索名称')}
          value={filterName}
          onChange={setFilterName}
          style={{ width: 200 }}
          showClear
        />
        <Select
          prefix={t('错误率')}
          value={filterErrorRate}
          onChange={setFilterErrorRate}
          style={{ width: 140 }}
          optionList={ERROR_RATE_OPTIONS.map((o) => ({
            value: o.value,
            label: o.label || t(o.labelKey),
          }))}
        />
        {admin && USER_FILTER_SCOPES.includes(scope) && (
          <Input
            prefix={t('用户名')}
            placeholder={t('精确匹配')}
            value={usernameInput}
            onChange={setUsernameInput}
            onEnterPress={() => setFilterUsername(usernameInput)}
            onBlur={() => setFilterUsername(usernameInput)}
            style={{ width: 180 }}
            showClear
          />
        )}
        <Input
          prefix={t('最低消耗')}
          value={filterMinQuota}
          onChange={setFilterMinQuota}
          style={{ width: 160 }}
          showClear
        />
        <Input
          prefix={t('最低请求')}
          value={filterMinRequests}
          onChange={setFilterMinRequests}
          style={{ width: 160 }}
          showClear
        />
      </div>

      <CardTable
        key={scope}
        columns={columns}
        dataSource={filteredData}
        loading={loading}
        rowKey={(_, index) => `${scope}-${index}`}
        hidePagination
      />
    </div>
  );
}
