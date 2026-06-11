import { describe, it, expect, beforeEach } from 'vitest';
import { routerRef } from '@/lib/router';

describe('routerRef', () => {
  beforeEach(() => {
    routerRef.current = null;
  });

  it('初始 current 为 null', () => {
    expect(routerRef.current).toBeNull();
  });

  it('可被赋值并读出（导出引用持有者，非快照副本）', () => {
    const fakeRouter = { navigate: () => Promise.resolve() } as unknown as NonNullable<typeof routerRef.current>;
    routerRef.current = fakeRouter;
    expect(routerRef.current).toBe(fakeRouter);
  });
});
