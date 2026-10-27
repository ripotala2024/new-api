/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Banner,
  Button,
  Empty,
  Form,
  Spin,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import {
  IconSearch,
  IconCopy,
  IconRefresh,
  IconDownload,
} from '@douyinfe/semi-icons';
import { ScrollText, FileText, CalendarDays } from 'lucide-react';
import CardPro from '../../components/common/ui/CardPro';
import { DATE_RANGE_PRESETS } from '../../constants/console.constants';
import { API, copy, createCardProPagination, showError, showSuccess, getUserIdFromLocalStorage } from '../../helpers';
import { useIsMobile } from '../../hooks/common/useIsMobile';

const { Text } = Typography;

function formatTime(ts) {
  if (ts == null || ts === '') return '-';
  if (typeof ts === 'number') {
    const ms = ts < 1e12 ? ts * 1000 : ts;
    return new Date(ms).toLocaleString();
  }
  return String(ts);
}

// 轨迹文件常见于几 KB 到几百 MB，用二进制单位便于和 OSS 控制台对照。
function formatSize(bytes) {
  if (typeof bytes !== 'number' || Number.isNaN(bytes) || bytes < 0) return '-';
  if (bytes === 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / Math.pow(1024, i);
  return `${i === 0 ? value : value.toFixed(value >= 100 ? 0 : 1)} ${units[i]}`;
}

// 分组用的归属日：优先取后端从对象路径解析出的 date_partition（令牌-月-日），
// 它才是文件真正落在哪一天。回退到 created_at 只为兼容月粒度与更早的历史对象
// ——那些路径里没有日信息，只能拿上传时刻近似。
function traceFileDayKey(item) {
  const partition = String(item?.date_partition || '');
  if (/^\d{4}-\d{2}-\d{2}$/.test(partition)) return partition;
  const created = String(item?.created_at || '');
  if (/^\d{4}-\d{2}-\d{2}/.test(created)) return created.slice(0, 10);
  return partition || '-';
}

function toUnixSeconds(v) {
  if (!v) return undefined;
  const d = v instanceof Date ? v : new Date(v);
  if (Number.isNaN(d.getTime())) return undefined;
  return Math.floor(d.getTime() / 1000);
}

// 前端暂时隐藏下载入口，后端 /api/traces/download 仍保留；需要放开时改为 true。
const SHOW_DOWNLOAD_BUTTON = false;

function TraceFileItem({ item, index, onDownload, t }) {
  const copyPath = async () => {
    const ok = await copy(item.full_path || '');
    if (ok) showSuccess(t('路径已复制'));
    else showError(t('复制失败'));
  };

  return (
    <div
      className='rounded-lg border mb-2 overflow-hidden'
      style={{
        borderColor: 'var(--semi-color-border)',
        background: 'var(--semi-color-bg-1)',
      }}
    >
      <div className='px-3 py-2.5 flex items-center gap-2'>
        <Tag size='small' color='white' className='flex-shrink-0'>
          #{index + 1}
        </Tag>
        <span className='flex-shrink-0 text-[var(--semi-color-primary)]'>
          <FileText size={16} />
        </span>
        <div className='flex-1 min-w-0'>
          <Text
            ellipsis={{ showTooltip: true }}
            className='font-mono text-xs block'
            style={{ color: 'var(--semi-color-text-1)' }}
          >
            {item.name || '-'}
          </Text>
          <Text type='tertiary' size='small' className='block truncate'>
            token:{item.token_id ?? '-'}
            {item.session_id ? (
              <span className='font-mono'> · {item.session_id}</span>
            ) : null}
          </Text>
        </div>
        <div className='hidden md:flex items-center gap-1.5 flex-shrink-0'>
          {/* 归属日来自对象路径（令牌-月-日），与 created_at（上传时刻）不同：
              跨零点归档的会话两者会差一天，按天取文件要看这个。 */}
          {item.date_partition ? (
            <Tag size='small' color='violet'>
              {item.date_partition}
            </Tag>
          ) : null}
          <Tag size='small' color='blue'>
            {formatSize(item.size)}
          </Tag>
          <Text type='tertiary' size='small' className='whitespace-nowrap'>
            {formatTime(item.created_at)}
          </Text>
        </div>
        <div className='flex items-center gap-1 flex-shrink-0'>
          <Button
            size='small'
            theme='borderless'
            type='tertiary'
            icon={<IconCopy />}
            onClick={copyPath}
            aria-label={t('复制路径')}
          />
          {SHOW_DOWNLOAD_BUTTON ? (
            <Button
              size='small'
              theme='solid'
              type='primary'
              icon={<IconDownload />}
              onClick={() => onDownload(item)}
            >
              {t('下载')}
            </Button>
          ) : null}
        </div>
      </div>

      {/* 移动端把体积与时间下移一行，避免主行挤压文件名 */}
      <div className='md:hidden px-3 pb-2.5 flex items-center gap-1.5 flex-wrap'>
        {item.date_partition ? (
          <Tag size='small' color='violet'>
            {item.date_partition}
          </Tag>
        ) : null}
        <Tag size='small' color='blue'>
          {formatSize(item.size)}
        </Tag>
        <Text type='tertiary' size='small'>
          {formatTime(item.created_at)}
        </Text>
      </div>
    </div>
  );
}

// 与使用日志页（useUsageLogsData）保持一致：默认查询当天 00:00 起至当前时刻 +1h。
// +1h 给客户端与服务端的时钟/时区偏差留余量，避免刚写入的轨迹文件落在区间外。
// 用函数而非常量：跨天后重置/兜底必须拿到新的当天区间，而不是页面加载那天的。
// 值用 Date 而非字符串：toUnixSeconds 走 new Date(v)，字符串 'YYYY-MM-DD HH:mm:ss'
// 在 Safari/iOS 上解析为 NaN。
function buildDefaultFilters() {
  const start = new Date();
  start.setHours(0, 0, 0, 0);
  return {
    token_name: '',
    token_key: '',
    session_id: '',
    time_range: [start, new Date(Date.now() + 3600 * 1000)],
  };
}

// 时间区间恒有默认值，不能算作用户主动施加的筛选条件。
const TIME_PARAM_KEYS = ['start_time', 'end_time'];

const DEFAULT_PAGE_SIZE = 20;

const TraceQuery = () => {
  const { t } = useTranslation();
  const isMobile = useIsMobile();
  const [formApi, setFormApi] = useState(null);
  const [loading, setLoading] = useState(false);
  const [source, setSource] = useState('');
  const [files, setFiles] = useState([]);
  const [message, setMessage] = useState('');
  const [activeFilters, setActiveFilters] = useState({});
  const [currentPage, setCurrentPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  // Form 的 initValues 只在挂载时生效，必须固定引用，否则每次 render 生成新 Date 会抖动。
  const [initialFilters] = useState(buildDefaultFilters);

  const buildParams = useCallback((values) => {
    const v = values || {};
    const params = {};
    if (String(v.token_name || '').trim()) params.token_name = String(v.token_name).trim();
    if (String(v.token_key || '').trim()) params.token_key = String(v.token_key).trim();
    if (String(v.session_id || '').trim()) params.session_id = String(v.session_id).trim();
    // 用户用 showClear 清空区间后仍回落到当天默认值，避免退化成一次全桶扫描。
    let range = Array.isArray(v.time_range) ? v.time_range : [];
    if (!toUnixSeconds(range[0]) || !toUnixSeconds(range[1])) {
      range = buildDefaultFilters().time_range;
    }
    const start = toUnixSeconds(range[0]);
    const end = toUnixSeconds(range[1]);
    if (start) params.start_time = start;
    if (end) params.end_time = end;
    return params;
  }, []);

  const fetchList = useCallback(
    async (values) => {
      setLoading(true);
      setMessage('');
      const params = buildParams(values);
      setActiveFilters(params);
      try {
        // skipErrorHandler：避免 axios 全局拦截器与本地 catch 各弹一次 toast
        const res = await API.get('/api/traces/files', {
          params,
          skipErrorHandler: true,
        });
        const data = res?.data || {};
        if (data.success === false) {
          throw new Error(data.message || data.error || t('查询失败'));
        }
        const list = Array.isArray(data.data?.files) ? data.data.files : [];
        setFiles(list);
        setSource(data.source || '');
        setCurrentPage(1);
        if (list.length === 0) {
          setMessage(data.message || t('当前条件下没有轨迹文件'));
        }
      } catch (err) {
        const msg =
          err?.response?.data?.message ||
          err?.response?.data?.error ||
          err?.message ||
          t('查询失败');
        setFiles([]);
        setSource('');
        setMessage(msg);
        setCurrentPage(1);
        if (
          err?.code === 'ERR_INVALID_URL' ||
          String(msg).includes('Invalid URL')
        ) {
          showError(
            t('请求地址无效，请确认前端已代理 /api 到后端（本机 dev 默认 :3000）'),
          );
        } else {
          showError(msg);
        }
      } finally {
        setLoading(false);
      }
    },
    [buildParams, t],
  );

  // 通过后端中转下载，后端设置 Content-Disposition 强制浏览器下载。
  const handleDownload = useCallback(async (item) => {
    if (!item?.full_path) {
      showError(t('文件路径缺失'));
      return;
    }

    try {
      const downloadUrl = `/api/traces/download?file=${encodeURIComponent(item.full_path)}`;
      const response = await fetch(downloadUrl, {
        headers: {
          'New-API-User': getUserIdFromLocalStorage(),
        },
      });

      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }

      const blob = await response.blob();
      const url = window.URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = item.name || 'trace.jsonl';
      document.body.appendChild(link);
      link.click();
      document.body.removeChild(link);
      window.URL.revokeObjectURL(url);
    } catch (err) {
      showError(t('下载失败') + ': ' + err.message);
    }
  }, [t]);

  // 进入页面默认加载列表（StrictMode 下用 ref 避免开发态双请求）
  const didInitRef = React.useRef(false);
  useEffect(() => {
    if (didInitRef.current) return;
    didInitRef.current = true;
    fetchList(initialFilters);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleSearch = () => {
    const values = formApi ? formApi.getValues() : buildDefaultFilters();
    fetchList(values);
  };

  const handleReset = () => {
    const defaults = buildDefaultFilters();
    formApi?.setValues(defaults);
    fetchList(defaults);
  };

  const pageCount = files.length;

  // 当前页的文件按归属日分组展示。分组只在页内进行，不跨页合并（分页仍是
  // 按文件数切片，日期只影响页内呈现）。
  //
  // 用 Map 归并而非「相邻合并」：后端按上传时间倒序返回，而归属日来自路径，
  // 跨零点归档的文件会插在其它日期之间，相邻合并会让同一天出现两个标题。
  const pageGroups = useMemo(() => {
    const start = (currentPage - 1) * pageSize;
    const byDay = new Map();
    files.slice(start, start + pageSize).forEach((item, idx) => {
      const key = traceFileDayKey(item);
      if (!byDay.has(key)) byDay.set(key, []);
      byDay.get(key).push({ item, globalIndex: start + idx });
    });
    // 日期倒序；解析不出日期的（'-'）排在最后。
    return [...byDay.entries()]
      .sort(([a], [b]) => {
        if (a === '-') return 1;
        if (b === '-') return -1;
        return b.localeCompare(a);
      })
      .map(([key, items]) => ({ key, label: key, items }));
  }, [files, currentPage, pageSize]);

  const handlePageChange = (page) => setCurrentPage(page);
  const handlePageSizeChange = (size) => {
    setPageSize(size);
    setCurrentPage(1);
  };

  const searchArea = (
    <Form
      getFormApi={setFormApi}
      initValues={initialFilters}
      labelPosition='inset'
      allowEmpty
      autoComplete='off'
      onSubmit={handleSearch}
    >
      <div className='flex flex-col gap-2 lg:flex-row lg:items-center'>
        <div className='flex-1 min-w-0 grid grid-cols-2 md:grid-cols-4 gap-2'>
          <Form.Input
            field='token_name'
            label={t('令牌名称')}
            placeholder={t('名称')}
            showClear
            style={{ width: '100%' }}
          />
          <Form.Input
            field='token_key'
            label={t('令牌 SK')}
            placeholder='sk-…'
            showClear
            style={{ width: '100%' }}
          />
          <Form.Input
            field='session_id'
            label={t('会话 ID')}
            placeholder='session'
            showClear
            style={{ width: '100%' }}
          />
          <Form.DatePicker
            field='time_range'
            label={t('时间')}
            type='dateTimeRange'
            density='compact'
            style={{ width: '100%' }}
            showClear
            presets={DATE_RANGE_PRESETS.map((preset) => ({
              text: t(preset.text),
              start: preset.start(),
              end: preset.end(),
            }))}
          />
        </div>
        <div className='flex items-center gap-2 flex-shrink-0'>
          <Button
            theme='solid'
            type='primary'
            htmlType='submit'
            icon={<IconSearch />}
            loading={loading}
          >
            {t('筛选')}
          </Button>
          <Button icon={<IconRefresh />} onClick={handleReset} disabled={loading}>
            {t('重置')}
          </Button>
        </div>
      </div>
    </Form>
  );

  const statsArea = (
    <div className='flex flex-wrap items-center gap-2'>
      <div className='flex items-center gap-1.5 mr-1'>
        <ScrollText size={16} className='text-[var(--semi-color-primary)]' />
        <Text strong>{t('会话轨迹')}</Text>
      </div>
      <Tag size='small' color='white'>
        {t('共')} {pageCount} {t('条')}
      </Tag>
      {source ? (
        <Tag
          size='small'
          color={
            source === 'redis' ? 'orange' : source === 'mixed' ? 'blue' : 'green'
          }
        >
          source: {source}
        </Tag>
      ) : null}
      {Object.keys(activeFilters).filter(
        (k) =>
          k !== 'limit' && !TIME_PARAM_KEYS.includes(k) && activeFilters[k],
      ).length > 0 ? (
        <Text type='tertiary' size='small'>
          {t('已应用筛选')}
        </Text>
      ) : (
        <Text type='tertiary' size='small'>
          {t('全部（未筛选）')}
        </Text>
      )}
    </div>
  );

  const paginationArea = createCardProPagination({
    currentPage,
    pageSize,
    total: pageCount,
    onPageChange: handlePageChange,
    onPageSizeChange: handlePageSizeChange,
    isMobile,
    pageSizeOpts: [10, 20, 50, 100],
    showSizeChanger: true,
    t,
  });

  return (
    <div className='mt-[60px] px-2 pb-6'>
      <CardPro
        type='type2'
        statsArea={statsArea}
        searchArea={searchArea}
        paginationArea={paginationArea}
        t={t}
      >
        {message && files.length === 0 ? (
          <Banner type='info' description={message} className='mb-3' closeIcon={null} />
        ) : null}

        <Spin spinning={loading}>
          {files.length === 0 && !loading ? (
            <Empty
              image={
                <div
                  className='flex items-center justify-center rounded-full'
                  style={{
                    width: 64,
                    height: 64,
                    background: 'var(--semi-color-fill-0)',
                    color: 'var(--semi-color-text-2)',
                  }}
                >
                  <IconSearch size='extra-large' />
                </div>
              }
              title={t('暂无轨迹文件')}
              description={
                <Text type='tertiary' size='small'>
                  {t('确认已开启 TRACE_ENABLED，并有 API 调用写入队列/OSS。')}
                </Text>
              }
            >
              <div className='mt-3 flex justify-center'>
                <Button onClick={handleSearch} icon={<IconRefresh />}>
                  {t('刷新')}
                </Button>
              </div>
            </Empty>
          ) : (
            <div>
              {pageGroups.map((group) => (
                <div key={group.key}>
                  <div className='flex items-center gap-2 px-1 pt-1 pb-1.5'>
                    <CalendarDays
                      size={14}
                      className='text-[var(--semi-color-text-2)]'
                    />
                    <Text
                      strong
                      size='small'
                      style={{ color: 'var(--semi-color-text-1)' }}
                    >
                      {group.label}
                    </Text>
                    <Tag size='small' color='white'>
                      {group.items.length}
                    </Tag>
                  </div>
                  {group.items.map(({ item, globalIndex }) => (
                    <TraceFileItem
                      key={item.full_path || globalIndex}
                      item={item}
                      index={globalIndex}
                      onDownload={handleDownload}
                      t={t}
                    />
                  ))}
                </div>
              ))}
            </div>
          )}
        </Spin>
      </CardPro>
    </div>
  );
};

export default TraceQuery;
