import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { Pagination } from './Pagination';

describe('Pagination', () => {
  it('renders range info', () => {
    render(<Pagination page={1} pageSize={50} total={128} onChange={() => {}} />);
    expect(screen.getByText('显示 1-50 / 128')).toBeInTheDocument();
  });
  it('disables prev on first page', () => {
    render(<Pagination page={1} pageSize={50} total={128} onChange={() => {}} />);
    expect(screen.getByRole('button', { name: '上一页' })).toBeDisabled();
  });
  it('disables next on last page', () => {
    render(<Pagination page={3} pageSize={50} total={128} onChange={() => {}} />);
    expect(screen.getByRole('button', { name: '下一页' })).toBeDisabled();
  });
  it('fires onChange with target page', () => {
    const onChange = vi.fn();
    render(<Pagination page={1} pageSize={50} total={128} onChange={onChange} />);
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    expect(onChange).toHaveBeenCalledWith(2);
  });
});
