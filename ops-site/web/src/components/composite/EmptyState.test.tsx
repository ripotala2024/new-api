import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { EmptyState } from './EmptyState';

describe('EmptyState', () => {
  it('renders empty variant message', () => {
    render(<EmptyState variant="empty" message="暂无数据" />);
    expect(screen.getByText('暂无数据')).toBeInTheDocument();
  });
  it('renders error variant with retry button', () => {
    const onRetry = vi.fn();
    render(<EmptyState variant="error" message="加载失败" onRetry={onRetry} />);
    fireEvent.click(screen.getByRole('button', { name: '重试' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });
});
