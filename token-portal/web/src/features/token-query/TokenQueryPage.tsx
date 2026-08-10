import { ReloadOutlined } from '@ant-design/icons';
import { Alert, App, Button, Card, Space, Typography } from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import LogFilters, {
  defaultFilter,
  rangeLabel,
  type FilterValue,
} from './components/LogFilters';
import LogTable from './components/LogTable';
import OverviewPanel from './components/OverviewPanel';
import { ApiError, fetchLogs, fetchOverview } from '../../lib/api';
import { BRAND } from '../../lib/brand';
import { useRequiredSession } from '../../lib/session-context';
import { LogType, type LogPage, type Overview } from '../../lib/types';

const { Text } = Typography;

/** 内容区限宽，与原先 Dashboard Content 对齐 */
const CONTENT_MAX_WIDTH = 1280;
const CONTENT_PADDING = 24;

/**
 * 令牌查询功能页：只负责筛选/概览/日志。
 * 顶栏品牌与退出由 AppLayout 承担。
 */
export default function TokenQueryPage() {
  const { session, onSessionExpired } = useRequiredSession();

  const [overview, setOverview] = useState<Overview | null>(null);
  const [overviewLoading, setOverviewLoading] = useState(true);
  const [overviewError, setOverviewError] = useState('');

  const [logPage, setLogPage] = useState<LogPage | null>(null);
  const [logLoading, setLogLoading] = useState(true);
  const [logError, setLogError] = useState('');

  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [logType, setLogType] = useState<number>(LogType.Consume);
  const [filter, setFilter] = useState<FilterValue>(defaultFilter);

  // 最近一次加载成功的页码，限流时用它回滚，避免分页器与表格内容脱节
  const lastGoodPage = useRef(1);
  const { message } = App.useApp();

  // 401 表示令牌已不可用，继续留在本页只会反复报错，直接退回登录。
  const handleError = useCallback(
    (err: unknown, setLocalError: (msg: string) => void) => {
      const msg = err instanceof Error ? err.message : '请求失败';
      if (err instanceof ApiError && err.status === 401) {
        onSessionExpired(msg);
        return;
      }
      setLocalError(msg);
    },
    [onSessionExpired],
  );

  // 只依赖筛选条件，不依赖页码 —— 聚合统计是主站较重的查询，
  // 翻页不该重复触发它。
  const loadOverview = useCallback(async () => {
    setOverviewLoading(true);
    setOverviewError('');
    try {
      setOverview(await fetchOverview(session, filter));
    } catch (err) {
      // 同 loadLogs：限流时保留已有统计，只轻提示。key 与日志侧一致，
      // 两个请求同时被限流也只弹一条。
      if (err instanceof ApiError && err.isRateLimited) {
        message.warning({ content: err.message, key: 'rate-limit' });
        return;
      }
      handleError(err, setOverviewError);
    } finally {
      setOverviewLoading(false);
    }
  }, [session, filter, handleError, message]);

  const loadLogs = useCallback(async () => {
    setLogLoading(true);
    setLogError('');
    try {
      setLogPage(
        await fetchLogs(session, {
          ...filter,
          page,
          pageSize,
          type: logType,
        }),
      );
      // 成功后记下这一页，供限流时回滚
      lastGoodPage.current = page;
    } catch (err) {
      // 限流不算失败：已加载的数据仍然有效，只提示并把页码退回上次成功的那页，
      // 否则分页器会高亮在一个并未加载成功的页上，与表格内容不一致。
      if (err instanceof ApiError && err.isRateLimited) {
        message.warning({ content: err.message, key: 'rate-limit' });
        if (lastGoodPage.current !== page) setPage(lastGoodPage.current);
        return;
      }
      handleError(err, setLogError);
    } finally {
      setLogLoading(false);
    }
  }, [session, filter, page, pageSize, logType, handleError, message]);

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  useEffect(() => {
    void loadLogs();
  }, [loadLogs]);

  function refreshAll() {
    void loadOverview();
    void loadLogs();
  }

  // 换筛选条件后原页码可能越界，重置到第一页；
  // 统计与日志各自的 effect 会因 filter 变化自动重跑。
  function applyFilter(next: FilterValue) {
    setFilter(next);
    setPage(1);
  }

  return (
    <div
      style={{
        padding: CONTENT_PADDING,
        maxWidth: CONTENT_MAX_WIDTH,
        margin: '0 auto',
        width: '100%',
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 12,
          marginBottom: 16,
        }}
      >
        <Text strong style={{ fontSize: 16 }}>
          令牌查询
        </Text>
        <Space>
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={refreshAll}
            loading={overviewLoading || logLoading}
          >
            刷新
          </Button>
        </Space>
      </div>

      <OverviewPanel
        data={overview}
        loading={overviewLoading}
        error={overviewError}
        rangeLabel={rangeLabel(filter)}
      />

      {/* 筛选夹在详情与表格之间。它同时约束上方的区间统计与下方的日志，
          故不塞进表格 header，独立成块以示作用范围。 */}
      <Card style={{ marginTop: 16 }} styles={{ body: { padding: '14px 16px' } }}>
        <LogFilters
          value={filter}
          loading={overviewLoading || logLoading}
          onChange={applyFilter}
        />
      </Card>

      {/* 单行提示而非带 description 的双行块：错误文案本身已足够具体，
          双行 Alert 在表格上方占掉一大条，视觉上比问题本身更吓人。
          带重试按钮，让用户不必去顶栏找刷新。 */}
      {logError && (
        <Alert
          type="error"
          message={logError}
          showIcon
          closable
          onClose={() => setLogError('')}
          action={
            <Button size="small" type="text" onClick={() => void loadLogs()}>
              重试
            </Button>
          }
          style={{ marginTop: 16 }}
        />
      )}

      <LogTable
        rows={logPage?.logs ?? []}
        total={logPage?.total ?? 0}
        page={page}
        pageSize={pageSize}
        type={logType}
        loading={logLoading}
        display={{
          // overview 未加载完时按主站缺省值（500000 quota = 1 美元）兜底，
          // 避免除以 0 或 undefined 让整列显示 NaN
          perUnit: overview?.quota_scale && overview.quota_scale > 0 ? overview.quota_scale : 500000,
          symbol: overview?.symbol ?? '$',
          isTokens: overview?.is_tokens ?? false,
        }}
        onPageChange={(p, size) => {
          setPage(p);
          setPageSize(size);
        }}
        onTypeChange={(t) => {
          setLogType(t);
          setPage(1);
        }}
      />

      <div style={{ textAlign: 'center', padding: '28px 0 8px' }}>
        <Text type="secondary" style={{ fontSize: 12 }}>
          © {new Date().getFullYear()} {BRAND.copyright}
        </Text>
      </div>
    </div>
  );
}
