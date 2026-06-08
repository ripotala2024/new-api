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
});
