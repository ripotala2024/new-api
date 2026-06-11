import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { HistoryPage } from '../history';
import { modeltestApi } from '@/features/modeltest/api';
import type { ListSessionsResponse } from '@/features/modeltest/types';
import type { AxiosResponse } from 'axios';

// ---------- Mock 路由 ----------
const mockNav = vi.fn();
vi.mock('@tanstack/react-router', () => ({
  createFileRoute: () => (opts: { component: unknown }) => opts,
  useNavigate: () => mockNav,
  useSearch: () => ({}),
}));

// ---------- Mock API ----------
vi.mock('@/features/modeltest/api', () => ({
  modeltestApi: {
    listSessions: vi.fn(),
    cloneSession: vi.fn(),
  },
}));
vi.mock('@/lib/notify', () => ({
  notify: { error: vi.fn(), success: vi.fn() },
}));

const mockedApi = vi.mocked(modeltestApi);

const axiosOk = <T,>(data: T) =>
  ({ data, status: 200, statusText: 'OK', headers: {}, config: {} }) as AxiosResponse<T>;

const emptyResp: ListSessionsResponse = { total: 0, page: 1, size: 20, items: [] };

const sessionItems: ListSessionsResponse = {
  total: 2,
  page: 1,
  size: 20,
  items: [
    {
      id: 1,
      provider_type: 'openai',
      base_url: 'https://api.openai.com',
      api_key_masked: 'sk-****',
      model: 'gpt-4o',
      label: '测试会话A',
      step1_result: 'pass',
      step2_result: 'pass',
      step3_result: 'pass',
      final_result: 'pass',
      created_by_name: 'admin',
      created_at: '2026-06-01T10:00:00Z',
      finalized_at: '2026-06-01T10:30:00Z',
    },
    {
      id: 2,
      provider_type: 'claude',
      base_url: 'https://api.anthropic.com',
      api_key_masked: 'sk-ant-****',
      model: 'claude-3-opus',
      label: '',
      step1_result: 'fail',
      step2_result: 'pending',
      step3_result: 'pending',
      final_result: 'fail',
      created_by_name: 'admin',
      created_at: '2026-06-02T09:00:00Z',
    },
  ],
};

describe('HistoryPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('加载时调用 listSessions，显示结果', async () => {
    mockedApi.listSessions.mockResolvedValue(axiosOk(sessionItems));
    render(<HistoryPage />);
    await waitFor(() => {
      expect(screen.getByText('gpt-4o')).toBeDefined();
      expect(screen.getByText('claude-3-opus')).toBeDefined();
    });
    expect(mockedApi.listSessions).toHaveBeenCalledWith({
      page: 1,
      size: 20,
      provider_type: undefined,
      final_result: undefined,
      search: undefined,
    });
  });

  it('无数据时显示"暂无数据"', async () => {
    mockedApi.listSessions.mockResolvedValue(axiosOk(emptyResp));
    render(<HistoryPage />);
    await waitFor(() => {
      expect(screen.getByText('暂无数据')).toBeDefined();
    });
  });

  it('共 N 条统计正确', async () => {
    mockedApi.listSessions.mockResolvedValue(axiosOk(sessionItems));
    render(<HistoryPage />);
    await waitFor(() => {
      expect(screen.getByText('共 2 条')).toBeDefined();
    });
  });

  it('点击"返回测试"跳转 /modeltest/', async () => {
    mockedApi.listSessions.mockResolvedValue(axiosOk(emptyResp));
    render(<HistoryPage />);
    await waitFor(() => screen.getByText('返回测试'));
    fireEvent.click(screen.getByText('返回测试'));
    expect(mockNav).toHaveBeenCalledWith({ to: '/modeltest/' });
  });

  it('点击"搜索"携带过滤参数重新请求', async () => {
    mockedApi.listSessions.mockResolvedValue(axiosOk(emptyResp));
    render(<HistoryPage />);
    await waitFor(() => screen.getByPlaceholderText('模型 / 标签 / BaseURL'));
    fireEvent.change(screen.getByPlaceholderText('模型 / 标签 / BaseURL'), {
      target: { value: 'gpt' },
    });
    fireEvent.click(screen.getByText('搜索'));
    await waitFor(() => {
      expect(mockedApi.listSessions).toHaveBeenLastCalledWith(
        expect.objectContaining({ search: 'gpt', page: 1 }),
      );
    });
  });

  it('克隆成功后跳转 /modeltest/', async () => {
    mockedApi.listSessions.mockResolvedValue(axiosOk(sessionItems));
    mockedApi.cloneSession.mockResolvedValue(axiosOk({ session_id: 99, created_at: '' }));
    render(<HistoryPage />);
    await waitFor(() => screen.getAllByText('克隆重测'));
    fireEvent.click(screen.getAllByText('克隆重测')[0]);
    await waitFor(() => {
      expect(mockedApi.cloneSession).toHaveBeenCalledWith(1);
      expect(mockNav).toHaveBeenCalledWith({ to: '/modeltest/' });
    });
  });
});
