import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { UpstreamStation } from '../../api/balanceApi';

vi.mock('../../api/balanceApi', () => ({
  balanceApi: {
    fetchStations: vi.fn(),
    updateThreshold: vi.fn(),
    createStation: vi.fn(),
    updateStation: vi.fn(),
    deleteStation: vi.fn(),
    pollStation: vi.fn(),
  },
}));
vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/lib/confirm', () => ({
  confirm: vi.fn(),
}));

import { balanceApi } from '../../api/balanceApi';
import { confirm } from '@/lib/confirm';
import { BalancePage } from './BalancePage';

const stations: UpstreamStation[] = [
  {
    id: 1,
    name: '充足站',
    type: 'new-api',
    base_url: 'https://a.example.com',
    enabled: true,
    latest_balance: {
      balance: 200, quota: 300, used_quota: 100, currency: 'USD',
      status: 'sufficient', ts: new Date().toISOString(),
    },
    threshold: { sufficient_min: 100, warning_min: 50 },
  },
  {
    id: 2,
    name: '告急站',
    type: 'custom',
    base_url: 'https://b.example.com',
    enabled: true,
    latest_balance: {
      balance: 5, quota: 300, used_quota: 295, currency: 'USD',
      status: 'insufficient', ts: new Date().toISOString(),
    },
  },
];

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <BalancePage />
    </QueryClientProvider>,
  );
}

describe('BalancePage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('渲染统计卡与站点表格，告急站排前', async () => {
    vi.mocked(balanceApi.fetchStations).mockResolvedValue(stations);
    renderPage();

    await waitFor(() => expect(screen.getByText('告急站')).toBeInTheDocument());
    expect(screen.getByText('充足站')).toBeInTheDocument();
    // 统计卡
    expect(screen.getByText('站点总数')).toBeInTheDocument();
    expect(screen.getByText('余额不足')).toBeInTheDocument();
    // 不足优先排序：告急站行在充足站行之前
    const rows = screen.getAllByRole('row');
    const order = rows.map((r) => r.textContent ?? '').join('|');
    expect(order.indexOf('告急站')).toBeLessThan(order.indexOf('充足站'));
  });

  it('空列表显示带行动指引的空态', async () => {
    vi.mocked(balanceApi.fetchStations).mockResolvedValue([]);
    renderPage();
    await waitFor(() => expect(screen.getByText('暂无上游站点')).toBeInTheDocument());
    expect(screen.getAllByRole('button', { name: /新增站点/ }).length).toBeGreaterThanOrEqual(1);
  });

  it('加载失败显示错误态与重试', async () => {
    vi.mocked(balanceApi.fetchStations).mockRejectedValue(new Error('boom'));
    renderPage();
    await waitFor(() => expect(screen.getByText(/加载失败/)).toBeInTheDocument());
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument();
  });

  it('删除站点：confirm 通过后调用 deleteStation', async () => {
    vi.mocked(balanceApi.fetchStations).mockResolvedValue(stations);
    vi.mocked(balanceApi.deleteStation).mockResolvedValue();
    vi.mocked(confirm).mockResolvedValue(true);
    renderPage();

    await waitFor(() => expect(screen.getByText('告急站')).toBeInTheDocument());
    const row = screen.getByText('告急站').closest('tr')!;
    fireEvent.click(within(row).getByRole('button', { name: '删除' }));
    await waitFor(() => expect(confirm).toHaveBeenCalled());
    await waitFor(() => expect(balanceApi.deleteStation).toHaveBeenCalledWith(2));
  });

  it('行内查询调用 pollStation', async () => {
    vi.mocked(balanceApi.fetchStations).mockResolvedValue(stations);
    vi.mocked(balanceApi.pollStation).mockResolvedValue({
      balance: 6, quota: 300, used_quota: 294, currency: 'USD',
      status: 'insufficient', ts: new Date().toISOString(),
    });
    renderPage();

    await waitFor(() => expect(screen.getByText('告急站')).toBeInTheDocument());
    const row = screen.getByText('告急站').closest('tr')!;
    fireEvent.click(within(row).getByRole('button', { name: '查询' }));
    await waitFor(() => expect(balanceApi.pollStation).toHaveBeenCalledWith(2));
  });
});
