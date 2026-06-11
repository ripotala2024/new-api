import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
  useChannelList,
  useManualProbe,
  useRestoreChannel,
  useBatchProbe,
  type ChannelListItem,
  type ManualProbeResult,
  type BatchProbeResultItem,
} from '@/api/channel';

// ---------- Mock API ----------

vi.mock('@/api/channel', () => ({
  useChannelList: vi.fn(),
  useManualProbe: vi.fn(),
  useRestoreChannel: vi.fn(),
  useBatchProbe: vi.fn(),
}));

vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() },
}));

vi.mock('@/lib/confirm', () => ({
  confirm: vi.fn(),
}));

import { notify } from '@/lib/notify';
import { confirm } from '@/lib/confirm';
import { ChannelListTable } from '../ChannelListTable';

// ---------- Fixtures ----------

const channels: ChannelListItem[] = [
  {
    id: 1,
    name: 'OpenAI 主力',
    type: 'OpenAI',
    type_raw: 1,
    status: 'enabled',
    status_raw: 1,
    group: 'default,vip',
    last_probe_status: 'success',
    last_probe_ts: '2026-06-01T10:00:00Z',
  },
  {
    id: 2,
    name: 'Anthropic 备用',
    type: 'Anthropic',
    type_raw: 14,
    status: 'disabled',
    status_raw: 2,
    group: 'default',
    last_probe_status: 'auth_failed',
    last_probe_ts: '2026-06-01T09:00:00Z',
  },
];

// mutation mock 工厂：可观察 mutate 调用并模拟回调
type MutateMock = ReturnType<typeof makeMutation>;
function makeMutation() {
  return {
    mutate: vi.fn(),
    isPending: false,
    variables: undefined as number | number[] | undefined,
  };
}

let manualProbe: MutateMock;
let restoreChannel: MutateMock;
let batchProbe: MutateMock;
const refetch = vi.fn();

function setChannels(data: ChannelListItem[] | undefined, opts: { isLoading?: boolean; error?: unknown } = {}) {
  vi.mocked(useChannelList).mockReturnValue({
    data,
    isLoading: opts.isLoading ?? false,
    error: opts.error ?? null,
    refetch,
  } as unknown as ReturnType<typeof useChannelList>);
}

beforeEach(() => {
  vi.clearAllMocks();
  manualProbe = makeMutation();
  restoreChannel = makeMutation();
  batchProbe = makeMutation();
  vi.mocked(useManualProbe).mockReturnValue(manualProbe as unknown as ReturnType<typeof useManualProbe>);
  vi.mocked(useRestoreChannel).mockReturnValue(restoreChannel as unknown as ReturnType<typeof useRestoreChannel>);
  vi.mocked(useBatchProbe).mockReturnValue(batchProbe as unknown as ReturnType<typeof useBatchProbe>);
  setChannels(channels);
});

describe('ChannelListTable', () => {
  it('默认仅显示启用渠道', () => {
    render(<ChannelListTable />);
    expect(screen.getByText('OpenAI 主力')).toBeInTheDocument();
    // 默认 statusFilter=enabled，禁用渠道不显示
    expect(screen.queryByText('Anthropic 备用')).not.toBeInTheDocument();
  });

  it('切到"全部"后显示禁用渠道', () => {
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: '全部' }));
    expect(screen.getByText('Anthropic 备用')).toBeInTheDocument();
  });

  it('关键字搜索过滤名称', () => {
    render(<ChannelListTable />);
    fireEvent.change(screen.getByPlaceholderText('搜索 名称 / ID'), {
      target: { value: 'anthropic' },
    });
    // anthropic 是禁用渠道，需先切全部才可见；此处验证启用集下搜不到 openai 以外
    fireEvent.click(screen.getByRole('button', { name: '全部' }));
    expect(screen.getByText('Anthropic 备用')).toBeInTheDocument();
    expect(screen.queryByText('OpenAI 主力')).not.toBeInTheDocument();
  });

  it('点击探活调用 manualProbe 并在成功时 toast', () => {
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: '探活' }));
    expect(manualProbe.mutate).toHaveBeenCalledWith(1, expect.any(Object));
    // 模拟成功回调
    const [, handlers] = manualProbe.mutate.mock.calls[0];
    const result: ManualProbeResult = {
      channel_id: 1,
      endpoint: '/v1/models',
      http_status: 200,
      success: true,
      duration_ms: 120,
      ts: '2026-06-01T10:01:00Z',
    };
    handlers.onSuccess(result);
    expect(notify.success).toHaveBeenCalledWith(expect.stringContaining('探活成功'));
  });

  it('探活失败回调走 error toast', () => {
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: '探活' }));
    const [, handlers] = manualProbe.mutate.mock.calls[0];
    handlers.onSuccess({
      channel_id: 1,
      endpoint: '/v1/models',
      http_status: 401,
      success: false,
      error_msg: 'unauthorized',
      duration_ms: 50,
      ts: '2026-06-01T10:01:00Z',
    } as ManualProbeResult);
    expect(notify.error).toHaveBeenCalledWith(expect.stringContaining('探活失败'));
  });

  it('禁用渠道显示恢复按钮，confirm 通过后调用 restore', async () => {
    vi.mocked(confirm).mockResolvedValue(true);
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: '全部' }));
    const row = screen.getByText('Anthropic 备用').closest('tr')!;
    fireEvent.click(within(row).getByRole('button', { name: '恢复' }));
    await waitFor(() => expect(confirm).toHaveBeenCalled());
    await waitFor(() => expect(restoreChannel.mutate).toHaveBeenCalledWith(2, expect.any(Object)));
  });

  it('恢复操作 confirm 取消则不调用 restore', async () => {
    vi.mocked(confirm).mockResolvedValue(false);
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: '全部' }));
    const row = screen.getByText('Anthropic 备用').closest('tr')!;
    fireEvent.click(within(row).getByRole('button', { name: '恢复' }));
    await waitFor(() => expect(confirm).toHaveBeenCalled());
    expect(restoreChannel.mutate).not.toHaveBeenCalled();
  });

  it('批量探活：confirm 通过后触发 mutate', async () => {
    vi.mocked(confirm).mockResolvedValue(true);
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: /批量探活筛选结果/ }));
    await waitFor(() => expect(confirm).toHaveBeenCalled());
    await waitFor(() => expect(batchProbe.mutate).toHaveBeenCalledWith([1], expect.any(Object)));
  });

  it('批量探活：confirm 取消则不 mutate', async () => {
    vi.mocked(confirm).mockResolvedValue(false);
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: /批量探活筛选结果/ }));
    await waitFor(() => expect(confirm).toHaveBeenCalled());
    expect(batchProbe.mutate).not.toHaveBeenCalled();
  });

  it('批量探活完成后汇总 toast', async () => {
    vi.mocked(confirm).mockResolvedValue(true);
    render(<ChannelListTable />);
    fireEvent.click(screen.getByRole('button', { name: /批量探活筛选结果/ }));
    await waitFor(() => expect(batchProbe.mutate).toHaveBeenCalled());
    const [, handlers] = batchProbe.mutate.mock.calls[0];
    const results: BatchProbeResultItem[] = [
      { channel_id: 1, http_status: 200, success: true, duration_ms: 100 },
    ];
    handlers.onSuccess(results);
    expect(notify.success).toHaveBeenCalledWith(expect.stringContaining('批量探活完成'));
  });

  it('加载中显示骨架', () => {
    setChannels(undefined, { isLoading: true });
    render(<ChannelListTable />);
    expect(screen.getByTestId('datatable-skeleton')).toBeInTheDocument();
  });

  it('错误态显示加载失败并可重试', () => {
    setChannels(undefined, { error: new Error('boom') });
    render(<ChannelListTable />);
    expect(screen.getByText('加载失败')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '重试' }));
    expect(refetch).toHaveBeenCalled();
  });
});
