import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { PageHeader } from '@/components/composite/PageHeader';

// 项目惯例：mock @tanstack/react-router 的 Link，避免搭真 router 上下文
vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children, className, 'aria-label': ariaLabel }: {
    to: string;
    children: React.ReactNode;
    className?: string;
    'aria-label'?: string;
  }) => (
    <a href={to} className={className} aria-label={ariaLabel}>
      {children}
    </a>
  ),
}));

describe('PageHeader', () => {
  it('渲染标题与副标题', () => {
    render(<PageHeader title="渠道详情" subtitle="OpenAI 官方" />);
    expect(screen.getByRole('heading', { name: '渠道详情' })).toBeInTheDocument();
    expect(screen.getByText('OpenAI 官方')).toBeInTheDocument();
  });

  it('back.to 渲染为 router Link', () => {
    render(<PageHeader title="渠道详情" back={{ to: '/channel' }} />);
    const link = screen.getByRole('link', { name: /返回/ });
    expect(link).toHaveAttribute('href', '/channel');
  });

  it('back.onClick 渲染为 button 并触发回调', () => {
    const onClick = vi.fn();
    render(<PageHeader title="渠道详情" back={{ onClick }} />);
    fireEvent.click(screen.getByRole('button', { name: /返回/ }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('actions 插槽渲染', () => {
    render(<PageHeader title="渠道详情" actions={<button>导出</button>} />);
    expect(screen.getByRole('button', { name: '导出' })).toBeInTheDocument();
  });

  it('无 back 时不渲染返回控件', () => {
    render(<PageHeader title="渠道详情" />);
    expect(screen.queryByRole('link', { name: /返回/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /返回/ })).not.toBeInTheDocument();
  });
});
