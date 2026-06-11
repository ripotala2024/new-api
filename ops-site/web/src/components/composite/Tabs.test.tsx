import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { Tabs } from './Tabs';

const ITEMS = [
  { id: 'a', label: '甲' },
  { id: 'b', label: '乙' },
] as const;

describe('Tabs', () => {
  it('renders tablist with aria attributes', () => {
    render(<Tabs items={ITEMS} active="a" onChange={() => {}}>面板</Tabs>);
    expect(screen.getByRole('tablist')).toBeInTheDocument();
    const tabA = screen.getByRole('tab', { name: '甲' });
    expect(tabA).toHaveAttribute('aria-selected', 'true');
    expect(tabA).toHaveAttribute('id', 'tab-a');
    expect(tabA).toHaveAttribute('aria-controls', 'tabpanel-a');
    expect(screen.getByRole('tab', { name: '乙' })).toHaveAttribute('aria-selected', 'false');
  });

  it('fires onChange when clicking inactive tab', () => {
    const onChange = vi.fn();
    render(<Tabs items={ITEMS} active="a" onChange={onChange} />);
    fireEvent.click(screen.getByRole('tab', { name: '乙' }));
    expect(onChange).toHaveBeenCalledWith('b');
  });

  it('renders children as panel content', () => {
    render(<Tabs items={ITEMS} active="a" onChange={() => {}}><div>内容X</div></Tabs>);
    expect(screen.getByText('内容X')).toBeInTheDocument();
  });
});
