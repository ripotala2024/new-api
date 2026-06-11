import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { FilterBar } from './FilterBar';

describe('FilterBar', () => {
  it('fires search onChange on input', () => {
    const onChange = vi.fn();
    render(<FilterBar search={{ value: '', onChange, placeholder: '搜索渠道' }} />);
    fireEvent.change(screen.getByPlaceholderText('搜索渠道'), { target: { value: 'x' } });
    expect(onChange).toHaveBeenCalledWith('x');
  });

  it('fires tab onChange and marks active', () => {
    const onChange = vi.fn();
    render(<FilterBar tabs={[{ value: 'all', options: [
      { label: '全部', value: 'all' }, { label: '启用', value: 'enabled' },
    ], onChange }]} />);
    fireEvent.click(screen.getByRole('button', { name: '启用' }));
    expect(onChange).toHaveBeenCalledWith('enabled');
  });

  it('renders children slot', () => {
    render(<FilterBar><span>自定义</span></FilterBar>);
    expect(screen.getByText('自定义')).toBeInTheDocument();
  });

  it('numberRanges fires onChange with from/to', () => {
    const onChange = vi.fn();
    render(
      <FilterBar numberRanges={[{ label: '额度', value: { from: '', to: '' }, onChange }]} />,
    );
    expect(screen.getByText('额度')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('最小'), { target: { value: '10' } });
    expect(onChange).toHaveBeenCalledWith({ from: '10', to: '' });
    fireEvent.change(screen.getByPlaceholderText('最大'), { target: { value: '99' } });
    expect(onChange).toHaveBeenCalledWith({ from: '', to: '99' });
  });

  it('dateRanges renders date inputs and fires onChange', () => {
    const onChange = vi.fn();
    const { container } = render(
      <FilterBar dateRanges={[{ label: '创建', value: { from: '', to: '' }, onChange }]} />,
    );
    const dates = container.querySelectorAll('input[type="date"]');
    expect(dates).toHaveLength(2);
    fireEvent.change(dates[0], { target: { value: '2026-06-01' } });
    expect(onChange).toHaveBeenCalledWith({ from: '2026-06-01', to: '' });
  });
});
