import { describe, it, expect, beforeEach } from 'vitest';
import { resolveAuthSource } from '@/lib/auth';

describe('resolveAuthSource', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('localStorage 有 access_token → token', () => {
    localStorage.setItem('access_token', 'abc');
    expect(resolveAuthSource()).toBe('token');
  });

  it('localStorage 无 access_token → cookie', () => {
    expect(resolveAuthSource()).toBe('cookie');
  });

  it('access_token 为空字符串 → cookie（不算令牌登录）', () => {
    localStorage.setItem('access_token', '');
    expect(resolveAuthSource()).toBe('cookie');
  });
});
