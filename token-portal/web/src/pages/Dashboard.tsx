import { LogoutOutlined, ReloadOutlined } from '@ant-design/icons';
import { Alert, App, Button, Card, Layout, Space, Typography } from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import LogFilters, {
  defaultFilter,
  rangeLabel,
  type FilterValue,
} from '../components/LogFilters';
import LogTable from '../components/LogTable';
import Logo from '../components/Logo';
import OverviewPanel from '../components/OverviewPanel';
import { ApiError, fetchLogs, fetchOverview } from '../lib/api';
import { BRAND } from '../lib/brand';
import { LogType, type LogPage, type Overview, type Session } from '../lib/types';

const { Header, Content } = Layout;
const { Text } = Typography;

/** 顶栏与内容区共用，保证两者左右边界对齐 */
const CONTENT_MAX_WIDTH = 1280;
const CONTENT_PADDING = 24;

interface Props {
  session: Session;
  onLogout: () => void;
  /** 令牌已失效，需退回登录页并提示 */
  onSessionExpired: (message: string) => void;
}

export default function Dashboard({ session, onLogout, onSessionExpired }: Props) {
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
    <Layout style={{ minHeight: '100vh', background: '#f5f7fb' }}>
      <Header
        style={{
          height: 56,
          lineHeight: 'normal',
          padding: 0,
          background: '#fff',
          borderBottom: '1px solid #eceef2',
          position: 'sticky',
          top: 0,
          zIndex: 10,
        }}
      >
        {/* 内层限宽并与 Content 同 padding，保证顶栏内容与下方卡片左右对齐 */}
        <div
          style={{
            height: '100%',
            maxWidth: CONTENT_MAX_WIDTH,
            margin: '0 auto',
            padding: `0 ${CONTENT_PADDING}px`,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 16,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
            <Logo size={26} />
            <span style={{ fontSize: 15, fontWeight: 600, whiteSpace: 'nowrap' }}>
              {BRAND.short}
            </span>
            <span style={{ color: '#d9d9d9' }}>/</span>
            <span style={{ fontSize: 14, color: '#595959', whiteSpace: 'nowrap' }}>
              {BRAND.product}
            </span>
          </div>
          <Space size={8}>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              onClick={refreshAll}
              loading={overviewLoading || logLoading}
            >
              刷新
            </Button>
            <Button size="small" icon={<LogoutOutlined />} onClick={onLogout}>
              退出
            </Button>
          </Space>
        </div>
      </Header>

      <Content
        style={{
          padding: CONTENT_PADDING,
          maxWidth: CONTENT_MAX_WIDTH,
          margin: '0 auto',
          width: '100%',
        }}
      >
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
            © {new Date().getFullYear()} {BRAND.company}
          </Text>
        </div>
      </Content>
    </Layout>
  );
}
