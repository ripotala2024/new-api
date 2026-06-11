import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { getOpsHealth } from '@/lib/health';

// 显式 mock BASE_PATH，让测试语义自包含，不依赖 env.ts 默认值
vi.mock('@/lib/env', () => ({ BASE_PATH: '/ops' }));

describe('getOpsHealth', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn());
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('调用 ${BASE_PATH}/health 而非裸 /health', async () => {
    const fetchMock = vi.mocked(global.fetch);
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ data: { mode: 'prod', version: '1.0.0' } }), { status: 200 }),
    );
    await getOpsHealth();
    const url = fetchMock.mock.calls[0][0] as string;
    expect(url).toBe('/ops/health');
  });

  it('200 返回解析后的 JSON', async () => {
    vi.mocked(global.fetch).mockResolvedValue(
      new Response(JSON.stringify({ data: { mode: 'prod', version: '1.0.0' } }), { status: 200 }),
    );
    const r = await getOpsHealth();
    expect(r).toEqual({ data: { mode: 'prod', version: '1.0.0' } });
  });

  it('非 200 返回 null', async () => {
    vi.mocked(global.fetch).mockResolvedValue(new Response('', { status: 500 }));
    const r = await getOpsHealth();
    expect(r).toBeNull();
  });
});
