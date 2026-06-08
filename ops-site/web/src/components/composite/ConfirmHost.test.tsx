import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { ConfirmHost } from './ConfirmHost';
import { confirm } from '@/lib/confirm';

describe('ConfirmHost', () => {
  beforeEach(() => render(<ConfirmHost />));

  it('resolves true when confirm button clicked', async () => {
    const p = confirm({ title: '禁用令牌', message: '确定？', confirmText: '禁用' });
    await screen.findByText('禁用令牌');
    fireEvent.click(screen.getByRole('button', { name: '禁用' }));
    await expect(p).resolves.toBe(true);
  });

  it('resolves false when cancel clicked', async () => {
    const p = confirm({ title: 'T', message: 'M' });
    await screen.findByText('T');
    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    await expect(p).resolves.toBe(false);
  });

  it('applies danger variant class on confirm button', async () => {
    confirm({ title: 'T', message: 'M', confirmText: 'Del', variant: 'danger' });
    const btn = await screen.findByRole('button', { name: 'Del' });
    expect(btn.className).toContain('bg-red');
  });
});
