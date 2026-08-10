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
  Collapsible,
  Empty,
  Form,
  Spin,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { IconSearch, IconCopy, IconRefresh } from '@douyinfe/semi-icons';
import { ScrollText, ChevronDown, ChevronRight } from 'lucide-react';
import CardPro from '../../components/common/ui/CardPro';
import { API, copy, createCardProPagination, showError, showSuccess } from '../../helpers';
import { useIsMobile } from '../../hooks/common/useIsMobile';

const { Text, Title } = Typography;

function pretty(value) {
  try {
    return JSON.stringify(value ?? null, null, 2);
  } catch {
    return String(value);
  }
}

function formatTime(ts) {
  if (ts == null || ts === '') return '-';
  if (typeof ts === 'number') {
    const ms = ts < 1e12 ? ts * 1000 : ts;
    return new Date(ms).toLocaleString();
  }
  return String(ts);
}

function durationLabel(duration) {
  if (typeof duration !== 'number' || Number.isNaN(duration)) return '-';
  if (duration >= 1) return `${duration.toFixed(2)} s`;
  return `${(duration * 1000).toFixed(1)} ms`;
}

function toUnixSeconds(v) {
  if (!v) return undefined;
  const d = v instanceof Date ? v : new Date(v);
  if (Number.isNaN(d.getTime())) return undefined;
  return Math.floor(d.getTime() / 1000);
}

function TraceItem({ item, index, defaultOpen }) {
  const [open, setOpen] = useState(!!defaultOpen);
  const model = item.model || item.request?.model || '-';
  const flowId = item.flow_id || '-';
  // status is authoritative when present; older records predate its capture and
  // still have to fall back to sniffing the response body.
  const hasError =
    typeof item.status === 'number'
      ? item.status >= 400
      : !!(item.response?.error || item.error);
  const tokenLabel =
    item.token_name ||
    (item.token_id != null ? `ID ${item.token_id}` : '-') +
      (item.token_key ? ` · ${item.token_key}` : '');

  const copyJson = async (label, value) => {
    const ok = await copy(pretty(value));
    if (ok) showSuccess(`${label} 已复制`);
    else showError('复制失败');
  };

  return (
    <div
      className='rounded-lg border mb-2 overflow-hidden'
      style={{
        borderColor: 'var(--semi-color-border)',
        background: 'var(--semi-color-bg-1)',
      }}
    >
      <button
        type='button'
        className='w-full text-left px-3 py-2.5 flex items-center gap-2 cursor-pointer transition-colors hover:bg-[var(--semi-color-fill-0)]'
        onClick={() => setOpen((v) => !v)}
      >
        <span className='flex-shrink-0 text-[var(--semi-color-text-2)]'>
          {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
        </span>
        <Tag size='small' color='white' className='flex-shrink-0'>
          #{index + 1}
        </Tag>
        <div className='flex-1 min-w-0'>
          <Text
            ellipsis={{ showTooltip: true }}
            className='font-mono text-xs block'
            style={{ color: 'var(--semi-color-text-1)' }}
          >
            {flowId}
          </Text>
          <Text type='tertiary' size='small' className='block truncate'>
            {item.token_name ? (
              <>
                {item.token_name}
                {item.token_key ? (
                  <span className='font-mono'> · {item.token_key}</span>
                ) : null}
                {item.session_id ? (
                  <span className='font-mono'> · {item.session_id}</span>
                ) : null}
              </>
            ) : (
              <>
                token:{item.token_id ?? '-'}
                {item.session_id ? (
                  <span className='font-mono'> · {item.session_id}</span>
                ) : null}
              </>
            )}
          </Text>
        </div>
        <div className='hidden md:flex items-center gap-1.5 flex-shrink-0'>
          <Tag size='small' color='blue'>
            {model}
          </Tag>
          {typeof item.status === 'number' ? (
            <Tag size='small' color={hasError ? 'red' : 'green'}>
              {item.status}
            </Tag>
          ) : null}
          <Tag size='small' color={hasError ? 'red' : 'grey'}>
            {durationLabel(item.duration)}
          </Tag>
          <Text type='tertiary' size='small' className='whitespace-nowrap'>
            {formatTime(item.timestamp)}
          </Text>
        </div>
      </button>

      <Collapsible isOpen={open}>
        <div
          className='px-3 pb-3 pt-1 border-t'
          style={{ borderColor: 'var(--semi-color-border)' }}
        >
          <div className='flex flex-wrap gap-1.5 mb-3'>
            <Tag size='small' color='violet'>
              {tokenLabel}
            </Tag>
            {item.session_id ? (
              <Tag size='small' color='white'>
                session: {item.session_id}
              </Tag>
            ) : null}
            <Tag size='small' color='blue'>
              {model}
            </Tag>
            {typeof item.status === 'number' ? (
              <Tag size='small' color={hasError ? 'red' : 'green'}>
                HTTP {item.status}
              </Tag>
            ) : null}
            <Tag size='small' color={hasError ? 'red' : 'grey'}>
              {durationLabel(item.duration)}
            </Tag>
            <Tag size='small' color='white'>
              {formatTime(item.timestamp)}
            </Tag>
          </div>

          <div className='grid gap-3 lg:grid-cols-2'>
            <div className='min-w-0'>
              <div className='flex items-center justify-between mb-1.5'>
                <Title heading={6} className='!m-0'>
                  Request
                </Title>
                <Button
                  size='small'
                  theme='borderless'
                  type='tertiary'
                  icon={<IconCopy />}
                  onClick={() => copyJson('Request', item.request ?? item)}
                >
                  复制
                </Button>
              </div>
              <pre
                className='m-0 overflow-auto rounded-md p-2.5 text-xs leading-relaxed font-mono'
                style={{
                  background: 'var(--semi-color-fill-0)',
                  maxHeight: 320,
                  border: '1px solid var(--semi-color-border)',
                }}
              >
                {pretty(item.request ?? item)}
              </pre>
            </div>
            <div className='min-w-0'>
              <div className='flex items-center justify-between mb-1.5'>
                <Title heading={6} className='!m-0'>
                  Response
                </Title>
                <Button
                  size='small'
                  theme='borderless'
                  type='tertiary'
                  icon={<IconCopy />}
                  onClick={() => copyJson('Response', item.response ?? {})}
                >
                  复制
                </Button>
              </div>
              <pre
                className='m-0 overflow-auto rounded-md p-2.5 text-xs leading-relaxed font-mono'
                style={{
                  background: 'var(--semi-color-fill-0)',
                  maxHeight: 320,
                  border: '1px solid var(--semi-color-border)',
                }}
              >
                {pretty(item.response ?? {})}
              </pre>
            </div>
          </div>
        </div>
      </Collapsible>
    </div>
  );
}

const EMPTY_FILTERS = {
  token_name: '',
  token_key: '',
  session_id: '',
  time_range: [],
};

const FETCH_LIMIT = 1000;
const DEFAULT_PAGE_SIZE = 20;

const TraceQuery = () => {
  const { t } = useTranslation();
  const isMobile = useIsMobile();
  const [formApi, setFormApi] = useState(null);
  const [loading, setLoading] = useState(false);
  const [source, setSource] = useState('');
  const [traces, setTraces] = useState([]);
  const [message, setMessage] = useState('');
  const [activeFilters, setActiveFilters] = useState({});
  const [currentPage, setCurrentPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);

  const buildParams = useCallback((values) => {
    const v = values || {};
    const params = { limit: FETCH_LIMIT };
    if (String(v.token_name || '').trim()) params.token_name = String(v.token_name).trim();
    if (String(v.token_key || '').trim()) params.token_key = String(v.token_key).trim();
    if (String(v.session_id || '').trim()) params.session_id = String(v.session_id).trim();
    const range = v.time_range || [];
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
        const res = await API.get('/api/traces', {
          params,
          skipErrorHandler: true,
        });
        const data = res?.data || {};
        if (data.success === false) {
          throw new Error(data.message || data.error || t('查询失败'));
        }
        const list = Array.isArray(data.traces) ? data.traces : [];
        setTraces(list);
        setSource(data.source || '');
        setCurrentPage(1);
        if (list.length === 0) {
          setMessage(t('当前条件下没有轨迹记录'));
        }
      } catch (err) {
        const msg =
          err?.response?.data?.message ||
          err?.response?.data?.error ||
          err?.message ||
          t('查询失败');
        setTraces([]);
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

  // 进入页面默认加载列表（StrictMode 下用 ref 避免开发态双请求）
  const didInitRef = React.useRef(false);
  useEffect(() => {
    if (didInitRef.current) return;
    didInitRef.current = true;
    fetchList(EMPTY_FILTERS);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleSearch = () => {
    const values = formApi ? formApi.getValues() : EMPTY_FILTERS;
    fetchList(values);
  };

  const handleReset = () => {
    formApi?.setValues(EMPTY_FILTERS);
    fetchList(EMPTY_FILTERS);
  };

  const pageCount = traces.length;
  const pageTraces = useMemo(() => {
    const start = (currentPage - 1) * pageSize;
    return traces.slice(start, start + pageSize);
  }, [traces, currentPage, pageSize]);

  const handlePageChange = (page) => setCurrentPage(page);
  const handlePageSizeChange = (size) => {
    setPageSize(size);
    setCurrentPage(1);
  };

  const searchArea = (
    <Form
      getFormApi={setFormApi}
      initValues={EMPTY_FILTERS}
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
      {Object.keys(activeFilters).filter((k) => k !== 'limit' && activeFilters[k])
        .length > 0 ? (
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
        {message && traces.length === 0 ? (
          <Banner type='info' description={message} className='mb-3' closeIcon={null} />
        ) : null}

        <Spin spinning={loading}>
          {traces.length === 0 && !loading ? (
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
              title={t('暂无轨迹')}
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
              {pageTraces.map((item, idx) => {
                const globalIndex = (currentPage - 1) * pageSize + idx;
                return (
                  <TraceItem
                    key={
                      item.flow_id ||
                      `${item.token_id}-${item.session_id}-${globalIndex}`
                    }
                    item={item}
                    index={globalIndex}
                    defaultOpen={globalIndex === 0}
                  />
                );
              })}
            </div>
          )}
        </Spin>
      </CardPro>
    </div>
  );
};

export default TraceQuery;
