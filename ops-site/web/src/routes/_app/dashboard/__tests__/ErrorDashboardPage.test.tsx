import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ErrorSummary } from '@/features/channel-errors/types';

// ---------- Mock 路由 ----------
const mockNav = vi.fn();
vi.mock('@tanstack/react-router', () => ({
  createFileRoute: () => (opts: { component: unknown }) => opts,
  useNavigate: () => mockNav,
  useSearch: () => ({}),
}));

// ---------- Mock API ----------
vi.mock('@/features/channel-errors/api', () => ({
  fetchErrorSummary: vi.fn(),
}));
vi.mock('@/api/channel', () => ({
  useChannelList: vi.fn(),
}));

import { fetchErrorSummary } from '@/features/channel-errors/api';
import { useChannelList } from '@/api/channel';
import { ErrorDashboardPage } from '../index';

const summary: ErrorSummary = {
  total: 42,
  distinct_channels: 3,
  distinct_codes: 2,
  channels: [
    { channel_id: 7, count: 30 },
    { channel_id: 9, count: 12 },
  ],
  codes: [
    { error_code: '502', count: 30 },
    { error_code: 'timeout', count: 12 },
  ],
  trend: [
    { bucket_start: '2026-06-11T10:00:00Z', error_code: '502', count: 30 },
    { bucket_start: '2026-06-11T11:00:00Z', error_code: 'timeout', count: 12 },
  ],
};

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <ErrorDashboardPage />
    </QueryClientProvider>,
  );
}

describe('ErrorDashboardPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(useChannelList).mockReturnValue({
      data: [{ id: 7, name: 'OpenAI 主力' }],
    } as unknown as ReturnType<typeof useChannelList>);
  });

  it('渲染统计卡与 Top-N 排行（渠道名映射）', async () => {
    vi.mocked(fetchErrorSummary).mockResolvedValue(summary);
    renderPage();

    await waitFor(() => expect(screen.getByText('42')).toBeInTheDocument());
    expect(screen.getByText(/错误总次数/)).toBeInTheDocument();
    expect(screen.getByText('涉及渠道')).toBeInTheDocument();
    // Top 渠道：有名称的映射为「名称 (#id)」，没有的退化为「渠道 #id」
    expect(screen.getByText('OpenAI 主力 (#7)')).toBeInTheDocument();
    expect(screen.getByText('渠道 #9')).toBeInTheDocument();
    // Top 错误码
    expect(screen.getByText('timeout')).toBeInTheDocument();
  });

  it('默认请求 24h 窗口与对应分桶', async () => {
    vi.mocked(fetchErrorSummary).mockResolvedValue(summary);
    renderPage();
    await waitFor(() => expect(fetchErrorSummary).toHaveBeenCalled());
    const arg = vi.mocked(fetchErrorSummary).mock.calls[0][0];
    expect(arg.bucket_sec).toBe(3600);
    expect(arg.top_n).toBe(10);
    expect(arg.end_time! - arg.start_time!).toBe(24 * 3600);
  });

  it('点击 Top 渠道行触发钻取导航', async () => {
    vi.mocked(fetchErrorSummary).mockResolvedValue(summary);
    renderPage();
    await waitFor(() => screen.getByText('OpenAI 主力 (#7)'));
    fireEvent.click(screen.getByText('OpenAI 主力 (#7)'));
    expect(mockNav).toHaveBeenCalledWith({ to: '/channel/$id', params: { id: '7' } });
  });

  it('切换时间窗 tab 写入 URL（replace）', async () => {
    vi.mocked(fetchErrorSummary).mockResolvedValue(summary);
    renderPage();
    await waitFor(() => screen.getByText('42'));
    fireEvent.click(screen.getByRole('button', { name: '7d' }));
    expect(mockNav).toHaveBeenCalledWith(
      expect.objectContaining({ search: expect.objectContaining({ range: '7d' }), replace: true }),
    );
  });

  it('加载失败显示错误态', async () => {
    vi.mocked(fetchErrorSummary).mockRejectedValue(new Error('boom'));
    renderPage();
    await waitFor(() => expect(screen.getByText(/加载失败/)).toBeInTheDocument());
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument();
  });
});
