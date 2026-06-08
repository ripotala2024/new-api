import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { StatCard, StatCardGroup } from './StatCard';

describe('StatCard', () => {
  it('renders label and value', () => {
    render(<StatCard label="全部渠道" value={128} />);
    expect(screen.getByText('全部渠道')).toBeInTheDocument();
    expect(screen.getByText('128')).toBeInTheDocument();
  });

  it('fires onClick when clicked', () => {
    const onClick = vi.fn();
    render(<StatCard label="已启用" value={96} onClick={onClick} />);
    fireEvent.click(screen.getByRole('button'));
    expect(onClick).toHaveBeenCalledOnce();
  });

  it('applies active style when active', () => {
    render(<StatCard label="异常" value={4} active onClick={() => {}} />);
    expect(screen.getByRole('button')).toHaveAttribute('aria-pressed', 'true');
  });

  it('group renders all children in a grid', () => {
    render(
      <StatCardGroup>
        <StatCard label="A" value={1} />
        <StatCard label="B" value={2} />
      </StatCardGroup>,
    );
    expect(screen.getByText('A')).toBeInTheDocument();
    expect(screen.getByText('B')).toBeInTheDocument();
  });
});
