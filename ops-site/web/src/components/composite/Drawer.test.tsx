import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { Drawer } from './Drawer';

describe('Drawer', () => {
  it('renders title and children when open', () => {
    render(<Drawer open title="渠道详情" onClose={() => {}}>内容</Drawer>);
    expect(screen.getByText('渠道详情')).toBeInTheDocument();
    expect(screen.getByText('内容')).toBeInTheDocument();
  });
  it('calls onClose when close button clicked', () => {
    const onClose = vi.fn();
    render(<Drawer open title="T" onClose={onClose}>x</Drawer>);
    fireEvent.click(screen.getByRole('button', { name: '关闭' }));
    expect(onClose).toHaveBeenCalledOnce();
  });
  it('renders nothing when closed', () => {
    render(<Drawer open={false} title="T" onClose={() => {}}>x</Drawer>);
    expect(screen.queryByText('T')).not.toBeInTheDocument();
  });
});
