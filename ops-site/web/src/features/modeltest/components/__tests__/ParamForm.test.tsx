import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi } from 'vitest';
import { ParamForm } from '../ParamForm';

describe('ParamForm', () => {
  it('disables submit when required fields missing', () => {
    render(<ParamForm onSubmit={vi.fn()} loading={false} />);
    expect(screen.getByRole('button', { name: /创建测试会话/ })).toBeDisabled();
  });

  it('rejects invalid base_url', async () => {
    const onSubmit = vi.fn();
    render(<ParamForm onSubmit={onSubmit} loading={false} />);
    await userEvent.type(screen.getByLabelText(/Base URL/), 'ftp://x');
    await userEvent.type(screen.getByLabelText(/API Key/), 'sk-1');
    await userEvent.type(screen.getByLabelText(/Model/), 'gpt');
    await userEvent.click(screen.getByRole('button', { name: /创建测试会话/ }));
    expect(onSubmit).not.toHaveBeenCalled();
    expect(screen.getByText(/必须以 http/)).toBeInTheDocument();
  });

  it('submits with valid input', async () => {
    const onSubmit = vi.fn();
    render(<ParamForm onSubmit={onSubmit} loading={false} />);
    await userEvent.type(screen.getByLabelText(/Base URL/), 'https://api.x/v1');
    await userEvent.type(screen.getByLabelText(/API Key/), 'sk-1');
    await userEvent.type(screen.getByLabelText(/Model/), 'gpt');
    await userEvent.click(screen.getByRole('button', { name: /创建测试会话/ }));
    expect(onSubmit).toHaveBeenCalledWith({
      provider_type: 'openai-compatible',
      base_url: 'https://api.x/v1',
      api_key: 'sk-1',
      model: 'gpt',
      label: '',
    });
  });

  it('toggles api key visibility', async () => {
    render(<ParamForm onSubmit={vi.fn()} loading={false} />);
    const input = screen.getByLabelText(/API Key/);
    expect(input).toHaveAttribute('type', 'password');
    await userEvent.click(screen.getByRole('button', { name: '显示' }));
    expect(input).toHaveAttribute('type', 'text');
    await userEvent.click(screen.getByRole('button', { name: '隐藏' }));
    expect(input).toHaveAttribute('type', 'password');
  });

  it('disables submit when loading=true even with all fields filled', async () => {
    render(<ParamForm onSubmit={vi.fn()} loading={true} />);
    await userEvent.type(screen.getByLabelText(/Base URL/), 'https://api.x/v1');
    await userEvent.type(screen.getByLabelText(/API Key/), 'sk-1');
    await userEvent.type(screen.getByLabelText(/Model/), 'gpt');
    expect(screen.getByRole('button', { name: /创建中/ })).toBeDisabled();
  });
});
